package storage

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// LinkedInfoRegister matches a string UUID against an actor-readable reference
// dimension. Archived spellings normalize without casting arbitrary text to UUID.
type LinkedInfoRegister struct {
	Register *metadata.InfoRegister
	Link     metadata.Field
	Scope    *Predicate
	Match    func(uuid.UUID) (bool, error)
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
	source := "SELECT CAST(" + project + " AS TEXT) FROM " + metadata.InfoRegTableName(l.Register.Name) + " " + alias + " WHERE " + where
	return "COALESCE((LOWER(TRIM(" + key + ")) IN (" + source + ")), FALSE)", append(args, params...), next, nil
}

func (db *DB) HasLinkedInfoRegister(ctx context.Context, linked *LinkedInfoRegister, id uuid.UUID) (bool, error) {
	condition, args, _, err := linked.predicateSQL(db.dialect, db.dialect.Placeholder(1), []any{id.String()}, 2)
	if err != nil {
		return false, err
	}
	var matched bool
	err = db.QueryRow(ctx, "SELECT "+condition, args...).Scan(&matched)
	return matched, err
}
