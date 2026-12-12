package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// LinkedInfoRegister resolves readable register rows for text UUIDs and typed references.
type LinkedInfoRegister struct {
	Register       *metadata.InfoRegister
	Link           metadata.Field
	Scope          *Predicate
	TypedKey       bool
	Match          func(uuid.UUID) (bool, error)
	MatchIfPresent func(uuid.UUID) (*bool, error)
	AtField        string
	WhenMissing    *Predicate
	MatchAt        func(uuid.UUID, any) (*bool, error)
}

func (l *LinkedInfoRegister) predicateSQL(d Dialect, key string, args []any, nextArg int) (string, []any, int, error) {
	if l.Register == nil || l.Link.RefEntity == "" {
		return "", nil, nextArg, fmt.Errorf("invalid linked_inforeg")
	}
	const alias = "ob_link_inforeg"
	project := alias + "." + metadata.ColumnName(l.Link)
	where := project + " IS NOT NULL"
	scope, params, next, err := PredicateSQLQualified(d, InfoRegisterPredicateEntity(l.Register), l.Scope, nextArg, alias)
	if err != nil {
		return "", nil, nextArg, err
	}
	if scope != "" {
		where += " AND (" + scope + ")"
	}
	if !l.TypedKey {
		project = "CAST(" + project + " AS TEXT)"
		key = "LOWER(TRIM(" + key + "))"
	}
	source := "SELECT " + project + " FROM " + metadata.InfoRegTableName(l.Register.Name) + " " + alias
	match := key + " IN (" + source + " WHERE " + where + ")"
	if l.WhenMissing == nil {
		return "COALESCE((" + match + "), FALSE)", append(args, params...), next, nil
	}
	// A linked row outside the visible scope is different from an absent link.
	return "CASE WHEN " + match + " THEN TRUE WHEN " + key + " IN (" + source +
		") THEN FALSE END", append(args, params...), next, nil
}

func (l *LinkedInfoRegister) predicateWithMissingSQL(d Dialect, entity *metadata.Entity, key, qualifier string, nextArg int) (string, []any, int, error) {
	match, args, next, err := l.predicateSQL(d, key, nil, nextArg)
	if err != nil {
		return "", nil, nextArg, err
	}
	fallback, params, after, err := PredicateSQLQualified(d, entity, l.WhenMissing, next, qualifier)
	if err != nil {
		return "", nil, nextArg, err
	}
	if fallback == "" {
		fallback = "FALSE"
	}
	return "(" + key + " IS NOT NULL AND COALESCE((" + match + "), (" + fallback + "), FALSE))",
		append(args, params...), after, nil
}

func (db *DB) LinkedInfoRegisterMatchIfPresent(ctx context.Context, linked *LinkedInfoRegister, id uuid.UUID) (*bool, error) {
	if linked.WhenMissing == nil || !linked.TypedKey || id == uuid.Nil {
		return nil, fmt.Errorf("invalid optional linked_inforeg")
	}
	d := db.dialect
	const alias = "ob_link_inforeg"
	scope, args, next, err := PredicateSQLQualified(d, InfoRegisterPredicateEntity(linked.Register), linked.Scope, 1, alias)
	if err != nil {
		return nil, err
	}
	if scope == "" {
		scope = "TRUE"
	}
	statement := fmt.Sprintf("SELECT MAX(CASE WHEN (%s) THEN 1 ELSE 0 END) FROM %s AS %s WHERE %s.%s = %s",
		scope, metadata.InfoRegTableName(linked.Register.Name), alias, alias, metadata.ColumnName(linked.Link), d.Placeholder(next))
	var matched sql.NullInt64
	if err := db.QueryRow(ctx, statement, append(args, idArg(d, id))...).Scan(&matched); err != nil {
		return nil, err
	}
	if !matched.Valid {
		return nil, nil
	}
	result := matched.Int64 == 1
	return &result, nil
}

func (l *LinkedInfoRegister) datedPredicateSQL(d Dialect, entity *metadata.Entity, keyColumn, qualifier string, nextArg int) (string, []any, int, error) {
	dateColumn, dateField, ok := predicateColumn(entity, l.AtField)
	if !ok || dateField == nil || dateField.Type != metadata.FieldTypeDate ||
		l.Register == nil || !l.Register.Periodic || l.Link.RefEntity == "" {
		return "", nil, nextArg, fmt.Errorf("invalid dated linked_inforeg")
	}
	if qualifier == "" {
		switch entity.Kind {
		case "inforeg":
			qualifier = metadata.InfoRegTableName(entity.Name)
		case "register":
			qualifier = metadata.RegisterTableName(entity.Name)
		case metadata.KindCatalog, metadata.KindDocument:
			qualifier = metadata.TableName(entity.Name)
		default:
			return "", nil, nextArg, fmt.Errorf("dated linked_inforeg requires a qualified source")
		}
	}
	alias := "ob_dated_inforeg"
	if strings.EqualFold(strings.Trim(qualifier, `"`), alias) {
		alias = "ob_dated_inforeg_scope"
	}
	scope, args, next, err := PredicateSQLQualified(d, InfoRegisterPredicateEntity(l.Register), l.Scope, nextArg, alias)
	if err != nil {
		return "", nil, nextArg, err
	}
	fallback, params, after, err := PredicateSQLQualified(d, entity, l.WhenMissing, next, qualifier)
	if err != nil {
		return "", nil, nextArg, err
	}
	if fallback == "" {
		fallback = "FALSE"
	}
	key := qualifyPredicateColumn(qualifier, keyColumn)
	date := linkedAssignmentTime(d, qualifyPredicateColumn(qualifier, dateColumn))
	subquery := l.latestScopeSQL(d, key, date, scope, alias)
	return "(" + key + " IS NOT NULL AND " + date + " IS NOT NULL AND COALESCE((" + subquery + "), (" +
		fallback + "), FALSE))", append(args, params...), after, nil
}

// The predicate is computed on the selected row so a later inaccessible
// assignment cannot make an earlier accessible row current again.
func (l *LinkedInfoRegister) latestScopeSQL(d Dialect, key, date, scope, alias string) string {
	if scope == "" {
		scope = "TRUE"
	}
	period := linkedAssignmentTime(d, alias+".period")
	return fmt.Sprintf("SELECT CASE WHEN (%s) THEN TRUE ELSE FALSE END FROM %s AS %s WHERE %s.%s = %s AND %s <= %s ORDER BY %s DESC LIMIT 1",
		scope, metadata.InfoRegTableName(l.Register.Name), alias, alias, metadata.ColumnName(l.Link), key, period, date, period)
}

// SQLite stores entity and register dates in different text formats.
func linkedAssignmentTime(d Dialect, expression string) string {
	if d.Name() == "sqlite" {
		return SQLiteRegisterPeriodFunction + "(" + expression + ")"
	}
	return expression
}

func (db *DB) LinkedInfoRegisterMatchAt(ctx context.Context, linked *LinkedInfoRegister, id uuid.UUID, at any) (*bool, error) {
	if linked.Register == nil || !linked.Register.Periodic || linked.Link.RefEntity == "" {
		return nil, fmt.Errorf("invalid dated linked_inforeg")
	}
	const alias = "ob_dated_inforeg"
	d := db.dialect
	scope, args, next, err := PredicateSQLQualified(d, InfoRegisterPredicateEntity(linked.Register), linked.Scope, 1, alias)
	if err != nil {
		return nil, err
	}
	// A register form can preserve an RFC3339 dimension as the exact
	// SQLite key of a historical row. Resolve the assignment at that instant.
	if raw, ok := at.(string); ok {
		if d.Name() == "sqlite" {
			if parsed, ok := ParseRegPeriod(raw); ok {
				at = parsed
			}
		} else if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			at = parsed
		}
	}
	point, ok := predicateTimeValue(at)
	if !ok {
		return nil, fmt.Errorf("invalid dated linked_inforeg timestamp")
	}
	date := linkedAssignmentTime(d, d.Placeholder(next+1))
	subquery := linked.latestScopeSQL(d, d.Placeholder(next), date, scope, alias)
	var match sql.NullBool
	if err := db.QueryRow(ctx, "SELECT ("+subquery+")", append(args, idArg(d, id), point.UTC())...).Scan(&match); err != nil {
		return nil, err
	}
	if !match.Valid {
		return nil, nil
	}
	return &match.Bool, nil
}

func (db *DB) HasLinkedInfoRegister(ctx context.Context, linked *LinkedInfoRegister, id uuid.UUID) (bool, error) {
	var key any = id.String()
	if linked.TypedKey {
		key = idArg(db.dialect, id)
	}
	condition, args, _, err := linked.predicateSQL(db.dialect, db.dialect.Placeholder(1), []any{key}, 2)
	if err != nil {
		return false, err
	}
	var matched bool
	err = db.QueryRow(ctx, "SELECT "+condition, args...).Scan(&matched)
	return matched, err
}
