package storage

import (
	"context"
	"fmt"

	"github.com/ivantit66/onebase/internal/metadata"
)

// UniqueCatalogKey counts all live catalog records, including rows outside
// the caller's scope. It validates a key but never grants access to the owner.
type UniqueCatalogKey struct {
	Catalog *metadata.Entity
	Field   metadata.Field
	Match   func(string) (bool, error)
}

func (k *UniqueCatalogKey) predicateSQL(d Dialect, valueExpr string, args []any, nextArg int) (string, []any, int, error) {
	if k.Catalog == nil || k.Catalog.Kind != metadata.KindCatalog || k.Field.Type != metadata.FieldTypeString {
		return "", nil, nextArg, fmt.Errorf("unique_catalog_key requires a catalog text field")
	}
	trim := "TRIM"
	if d.Name() == "postgres" {
		trim = "BTRIM"
	}
	normalized := func(expr string, arg int) string {
		return "NULLIF(" + trim + "(" + expr + ", " + d.Placeholder(arg) + "), '')"
	}
	const alias = "ob_rls_key_owner"
	left := normalized(valueExpr, nextArg)
	key := normalized(alias+"."+metadata.ColumnName(k.Field), nextArg+1)
	sql := "COALESCE((" + left + " IN (SELECT " + key + " FROM " + metadata.TableName(k.Catalog.Name) + " " + alias +
		" WHERE " + alias + ".deletion_mark = " + boolFalseLit(d) + " GROUP BY 1 HAVING COUNT(*) = 1)), FALSE)"
	return sql, append(args, whitespaceForTrimSpace, whitespaceForTrimSpace), nextArg + 2, nil
}

func (db *DB) HasUniqueCatalogKey(ctx context.Context, k *UniqueCatalogKey, value string) (bool, error) {
	condition, args, _, err := k.predicateSQL(db.dialect, db.dialect.Placeholder(1), []any{value}, 2)
	if err != nil {
		return false, err
	}
	var match bool
	err = db.QueryRow(ctx, "SELECT "+condition, args...).Scan(&match)
	return match, err
}
