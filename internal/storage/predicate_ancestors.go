package storage

import (
	"fmt"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

func referenceAncestorsSQL(d Dialect, p Predicate, column string, nextArg int) (string, []any, int, error) {
	const folder = "ob_scope_folder"
	inner, args, next, err := predicateSQL(d, p.RefEntity, *p.RefPredicate, nextArg, folder)
	if err != nil {
		return "", nil, nextArg, err
	}
	query := fmt.Sprintf(`(%s IS NULL OR %s IN (
        WITH RECURSIVE scoped_folders(id, parent_id) AS (
            SELECT %s.id, %s.parent_id FROM %s AS %s WHERE %s.is_folder AND (%s)
        ), visible_folders(id) AS (
            SELECT id FROM scoped_folders WHERE parent_id IS NULL
            UNION
            SELECT child.id FROM scoped_folders AS child JOIN visible_folders AS parent ON child.parent_id = parent.id
        ) SELECT id FROM visible_folders))`,
		column, column, folder, folder, metadata.TableName(p.RefEntity.Name), folder, folder, inner)
	return query, args, next, nil
}

func matchReferenceAncestors(row map[string]any, p Predicate, resolve PredicateRefResolver) bool {
	seen := map[uuid.UUID]bool{}
	for {
		value, _ := rowValue(row, p.Field)
		if isPredicateNull(value) {
			return true
		}
		id, ok := parseAnyUUID(value)
		if !ok || seen[id] || resolve == nil || p.RefEntity == nil {
			return false
		}
		seen[id] = true
		row, ok = resolve(p.RefEntity, id)
		if !ok || row == nil {
			return false
		}
		folderFlag, _ := rowValue(row, "is_folder")
		folder, _ := parseAnyBool(folderFlag)
		if !folder || matchPredicateTruth(row, *p.RefPredicate, resolve) != predicateTrue {
			return false
		}
	}
}
