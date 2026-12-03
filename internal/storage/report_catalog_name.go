package storage

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// ReadCatalogNameReference projects only the ID of a named catalog element.
// Its caller must validate the catalog and name from trusted configuration.
func (db *DB) ReadCatalogNameReference(ctx context.Context, catalog *metadata.Entity, name string) (uuid.UUID, int, error) {
	if catalog == nil || catalog.Kind != metadata.KindCatalog || name == "" {
		return uuid.Nil, 0, fmt.Errorf("invalid catalog name descriptor")
	}
	d := db.Dialect()
	column := metadata.ColumnName(metadata.Field{Name: "Наименование", Type: metadata.FieldTypeString})
	where := column + " = " + d.Placeholder(1) + " AND " + deletionMarkWhere(d, true)
	if folders := folderScopeWhere(d, catalog, false, true); folders != "" {
		where += " AND " + folders
	}
	sqlText := fmt.Sprintf("SELECT id FROM %s WHERE %s LIMIT 2", metadata.TableName(catalog.Name), where)
	rows, err := db.Query(ctx, sqlText, name)
	if err != nil {
		return uuid.Nil, 0, err
	}
	defer rows.Close()
	var id uuid.UUID
	count := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return uuid.Nil, 0, err
		}
		id, err = uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return uuid.Nil, 0, fmt.Errorf("invalid catalog element ID")
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return uuid.Nil, 0, err
	}
	if count != 1 {
		return uuid.Nil, count, nil
	}
	return id, count, nil
}

// ReadCatalogSubtree provides a trusted membership parameter for a report.
// The report query still enforces the visible rows of the source catalog.
func (db *DB) ReadCatalogSubtree(ctx context.Context, catalog *metadata.Entity, name, code string) ([]any, error) {
	if catalog == nil || catalog.Kind != metadata.KindCatalog || !catalog.Hierarchical || name == "" || code == "" {
		return nil, fmt.Errorf("invalid report catalog subtree descriptor")
	}
	table := metadata.TableName(catalog.Name)
	d := db.Dialect()
	primary := fmt.Sprintf(`SELECT id FROM %s WHERE is_folder AND NOT deletion_mark AND наименование = %s AND код = %s`,
		table, d.Placeholder(1), d.Placeholder(2))
	descendants := fmt.Sprintf(`WITH RECURSIVE tree(id) AS (
		%s
		UNION
		SELECT child.id FROM %s child JOIN tree parent ON child.parent_id = parent.id
		WHERE NOT child.deletion_mark
	) SELECT id FROM tree`, primary, table)
	rows, err := db.Query(ctx, descendants, name, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []any
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
