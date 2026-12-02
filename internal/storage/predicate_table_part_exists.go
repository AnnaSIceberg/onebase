package storage

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// TablePartExists restricts a parent to those with at least one matching row.
type TablePartExists struct {
	Owner            *metadata.Entity
	Part             *metadata.TablePart
	RecorderRegister *metadata.Register
	Scope            *Predicate
	Match            func(uuid.UUID) (bool, error)
	OwnerValueField  *metadata.Field
	MatchOwnerValue  func(string) (bool, error)
}

func (p *TablePartExists) predicateSQL(d Dialect, parent, outerAlias string, correlated bool, args []any, nextArg int) (string, []any, int, error) {
	if p.Owner == nil || (p.Part == nil) == (p.RecorderRegister == nil) || p.Scope == nil {
		return "", nil, nextArg, fmt.Errorf("table-part existence predicate requires a scoped table part")
	}
	alias := "ob_rls_part"
	if strings.EqualFold(strings.Trim(outerAlias, `"`), alias) {
		alias = "ob_rls_part_scope"
	}
	var row *metadata.Entity
	var table string
	parentColumn := alias + ".parent_id"
	prefix := ""
	if p.RecorderRegister != nil {
		if p.Owner.Kind != metadata.KindDocument || !p.Owner.Posting {
			return "", nil, nextArg, fmt.Errorf("register movement predicate requires a posting document")
		}
		row = RegisterPredicateEntity(p.RecorderRegister)
		table = metadata.RegisterTableName(row.Name)
		parentColumn = alias + ".recorder"
		prefix = alias + ".recorder_type = " + d.Placeholder(nextArg) + " AND "
		args = append(args, p.Owner.Name)
		nextArg++
	} else {
		row = &metadata.Entity{Fields: p.Part.Fields}
		table = metadata.TablePartTableName(p.Owner.Name, p.Part.Name)
	}
	where, params, next, err := PredicateSQLQualified(d, row, p.Scope, nextArg, alias)
	if err != nil {
		return "", nil, nextArg, err
	}
	if where == "" {
		return "", nil, nextArg, fmt.Errorf("table-part existence predicate has an empty scope")
	}
	if correlated {
		condition := "EXISTS (SELECT 1 FROM " + table + " " + alias + " WHERE " + parentColumn + " = " + parent + " AND " + prefix + "(" + where + "))"
		return condition, append(args, params...), next, nil
	}
	condition := parent + " IN (SELECT " + parentColumn + " FROM " + table + " " + alias + " WHERE " + prefix + "(" + where + "))"
	return "COALESCE((" + condition + "), FALSE)", append(args, params...), next, nil
}

// whitespaceForTrimSpace matches the Unicode White_Space set used by strings.TrimSpace.
const whitespaceForTrimSpace = "\t\n\v\f\r \u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000"

func (p *TablePartExists) ownerValueSQL(d Dialect, valueExpr string, args []any, nextArg int) (string, []any, int, error) {
	if p.Owner == nil || p.Owner.Kind != metadata.KindCatalog || p.OwnerValueField == nil {
		return "", nil, nextArg, fmt.Errorf("table-part owner value requires a catalog field")
	}
	const ownerAlias = "ob_rls_tp_owner"
	trim := "TRIM"
	if d.Name() == "postgres" {
		trim = "BTRIM"
	}
	field := ownerAlias + "." + metadata.ColumnName(*p.OwnerValueField)
	key := "NULLIF(" + trim + "(" + field + ", " + d.Placeholder(nextArg) + "), '')"
	where, values, next, err := p.predicateSQL(d, ownerAlias+".id", ownerAlias, true, append(args, whitespaceForTrimSpace), nextArg+1)
	if err != nil {
		return "", nil, nextArg, err
	}
	sql := "COALESCE((" + valueExpr + " IN (SELECT " + key + " FROM " + metadata.TableName(p.Owner.Name) + " AS " +
		ownerAlias + " WHERE " + ownerAlias + ".deletion_mark = " + boolFalseLit(d) + " AND " + where + ")), FALSE)"
	return sql, values, next, nil
}

func (db *DB) HasMatchingTablePartValue(ctx context.Context, p *TablePartExists, value string) (bool, error) {
	if value == "" {
		return false, nil
	}
	condition, args, _, err := p.ownerValueSQL(db.dialect, db.dialect.Placeholder(1), []any{value}, 2)
	if err != nil {
		return false, err
	}
	var match bool
	err = db.QueryRow(ctx, "SELECT "+condition, args...).Scan(&match)
	return match, err
}

func (db *DB) HasMatchingTablePart(ctx context.Context, p *TablePartExists, parent uuid.UUID) (bool, error) {
	d := db.dialect
	sql, args, _, err := p.predicateSQL(d, d.Placeholder(1), "", true, []any{idArg(d, parent)}, 2)
	if err != nil {
		return false, err
	}
	rows, err := db.Query(ctx, "SELECT 1 WHERE "+sql, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	return rows.Next(), rows.Err()
}
