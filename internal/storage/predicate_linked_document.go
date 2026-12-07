package storage

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

type LinkedDocumentPath struct {
	TablePart *metadata.TablePart
	Field     metadata.Field
}

// LinkedCatalogReference correlates a reference on the source row with a path on the linked catalog.
type LinkedCatalogReference struct {
	Source    metadata.Field
	Target    []ReferencePathStep
	WhenEmpty []ReferencePathStep
}

type LinkedDocument struct {
	Document        *metadata.Entity
	RequireAll      bool
	TextKey         bool
	Links           []LinkedDocumentPath
	Scope           *Predicate
	Match           func(uuid.UUID) (bool, error)
	MatchText       func(string) (bool, error)
	References      []LinkedCatalogReference
	RecordsOnly     bool
	MatchReferences func(uuid.UUID, []uuid.UUID) (bool, error)
}

// List/query policies and individual object checks use the same visible links.
// Only resolved metadata supplies identifiers. User values are SQL parameters.
func (l *LinkedDocument) predicateSQL(d Dialect, reference string, comparisons []string, args []any, nextArg int) (string, []any, int, error) {
	const owner = "ob_link_owner"
	const part = "ob_link_part"
	if l.Document == nil || len(l.Links) == 0 || len(comparisons) != len(l.References) {
		return "", nil, nextArg, fmt.Errorf("invalid linked_document")
	}
	table := metadata.TableName(l.Document.Name)
	var sources []string
	for _, path := range l.Links {
		projection := owner + "." + metadata.ColumnName(path.Field)
		from := table + " " + owner
		if path.TablePart != nil {
			projection = part + "." + metadata.ColumnName(path.Field)
			from += " JOIN " + metadata.TablePartTableName(l.Document.Name, path.TablePart.Name) +
				" " + part + " ON " + part + ".parent_id = " + owner + ".id"
		}
		scope, params, next, err := PredicateSQLQualified(d, l.Document, l.Scope, nextArg, owner)
		if err != nil {
			return "", nil, nextArg, err
		}
		conditions := owner + ".deletion_mark = FALSE AND " + projection + " IS NOT NULL"
		if l.RecordsOnly && l.Document.Hierarchical {
			conditions += " AND " + owner + ".is_folder = FALSE"
		}
		for index, comparison := range l.References {
			equal := referencePathSQL(comparison.Target, owner) + " = " + comparisons[index]
			if len(comparison.WhenEmpty) != 0 {
				empty := referencePathSQL(comparison.WhenEmpty, owner)
				equal = empty + " IS NULL OR CAST(" + empty + " AS TEXT) = '" + uuid.Nil.String() + "' OR " + equal
			}
			conditions += " AND (" + equal + ")"
		}
		if l.TextKey {
			conditions += " AND " + projection + " <> ''"
		}
		if l.RequireAll {
			visible := "1"
			if scope != "" {
				visible = "CASE WHEN (" + scope + ") THEN 1 ELSE 0 END"
			}
			projection += " AS linked_id, " + visible + " AS visible"
		} else if scope != "" {
			conditions += " AND (" + scope + ")"
		}
		sources = append(sources, "SELECT "+projection+" FROM "+from+" WHERE "+conditions)
		args = append(args, params...)
		nextArg = next
	}
	links := strings.Join(sources, " UNION ALL ")
	if l.RequireAll {
		links = "SELECT linked_id FROM (" + links + ") AS ob_link_scope GROUP BY linked_id HAVING MIN(visible) = 1"
	}
	condition := reference + " IN (" + links + ")"
	return "COALESCE((" + condition + "), " + "FALSE" + ")", args, nextArg, nil
}

func (db *DB) HasLinkedDocument(ctx context.Context, linked *LinkedDocument, id uuid.UUID) (bool, error) {
	return db.hasLinkedDocument(ctx, linked, idArg(db.dialect, id))
}

func (db *DB) HasLinkedDocumentText(ctx context.Context, linked *LinkedDocument, key string) (bool, error) {
	return db.hasLinkedDocument(ctx, linked, key)
}

func (db *DB) HasLinkedCatalogReferences(ctx context.Context, linked *LinkedDocument, key uuid.UUID, references []uuid.UUID) (bool, error) {
	return db.findLinkedDocument(ctx, linked, idArg(db.dialect, key), references)
}

func (db *DB) hasLinkedDocument(ctx context.Context, linked *LinkedDocument, key any) (bool, error) {
	return db.findLinkedDocument(ctx, linked, key, nil)
}

func (db *DB) findLinkedDocument(ctx context.Context, linked *LinkedDocument, key any, references []uuid.UUID) (bool, error) {
	d := db.dialect
	args := []any{key}
	comparisons := make([]string, 0, len(references))
	for _, ref := range references {
		comparisons = append(comparisons, d.Placeholder(len(args)+1))
		args = append(args, idArg(d, ref))
	}
	condition, args, _, err := linked.predicateSQL(d, d.Placeholder(1), comparisons, args, len(args)+1)
	if err != nil {
		return false, err
	}
	rows, err := db.Query(ctx, "SELECT 1 WHERE "+condition, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	return rows.Next(), rows.Err()
}
