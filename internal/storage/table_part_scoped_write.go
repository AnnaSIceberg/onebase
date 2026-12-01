package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// ErrScopedTablePartWriteDenied marks a row outside the actor's table-part scope.
var ErrScopedTablePartWriteDenied = errors.New("значение ссылки строки недоступно")

// ReplaceVisibleTablePartRows saves the order submitted by the actor. Rows
// outside the reference filter keep their stored identity and position. The
// caller updates the parent in the same transaction before replacing rows.
func (db *DB) ReplaceVisibleTablePartRows(ctx context.Context, entityName string, parentID uuid.UUID,
	rows []map[string]any, tp metadata.TablePart, visible *Predicate) error {
	if !HasTx(ctx) || visible == nil {
		return fmt.Errorf("scoped table part replacement requires a transaction and a scope")
	}
	if len(tp.ReadRowsByReferences) != 0 {
		if err := db.checkVisibleTablePartRows(ctx, rows, tp, visible); err != nil {
			return err
		}
		return db.replaceTablePartRows(ctx, entityName, tp.Name, parentID, rows, tp, true, visible)
	}
	reference, ok := tp.RowReadReference()
	if !ok || (!visible.Deny && (visible.Field != reference.Name || visible.RefEntity == nil ||
		visible.RefEntity.Name != reference.RefEntity || visible.RefPredicate == nil)) {
		return fmt.Errorf("invalid table part scope for %s", tp.Name)
	}
	if visible.Deny {
		if len(rows) == 0 {
			return nil
		}
		return fmt.Errorf("%s: %w", tp.Name, ErrScopedTablePartWriteDenied)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		value, _ := canonicalFieldValue(row, reference.Name)
		if visible.TextReference {
			if provider, ok := value.(uuidProvider); ok {
				value = provider.GetRefUUID()
			}
			if text, ok := value.(string); ok {
				value = strings.ToLower(strings.Trim(text, " "))
			}
		}
		ref, ok := parseAnyUUID(value)
		if !ok || ref == uuid.Nil || (visible.TextReference && value != ref.String()) {
			return fmt.Errorf("%s, строка %d: %w", tp.Name, i+1, ErrScopedTablePartWriteDenied)
		}
		ids[i] = ref
	}
	allowed, err := db.GetByIDsFiltered(ctx, visible.RefEntity, ids, visible.RefPredicate)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if _, found := allowed[id.String()]; !found {
			return fmt.Errorf("%s, строка %d: %w", tp.Name, i+1, ErrScopedTablePartWriteDenied)
		}
	}
	return db.replaceTablePartRows(ctx, entityName, tp.Name, parentID, rows, tp, true, visible)
}

func (db *DB) checkVisibleTablePartRows(ctx context.Context, rows []map[string]any, tp metadata.TablePart, visible *Predicate) error {
	type referenceKey struct {
		entity string
		id     uuid.UUID
	}
	refs := make(map[referenceKey]map[string]any)
	var lookupErr error
	resolve := func(entity *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
		key := referenceKey{entity: entity.Name, id: id}
		if row, found := refs[key]; found {
			return row, row != nil
		}
		row, err := db.GetByID(ctx, entity.Name, id, entity)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			lookupErr = err
		}
		refs[key] = row
		return row, row != nil
	}
	for i, row := range rows {
		allowed := MatchPredicateWithRefs(row, visible, resolve)
		if lookupErr != nil {
			return lookupErr
		}
		if !allowed {
			return fmt.Errorf("%s, строка %d: %w", tp.Name, i+1, ErrScopedTablePartWriteDenied)
		}
	}
	return nil
}

func (db *DB) tablePartWriteSlots(ctx context.Context, table, where string, args []any) ([]int64, int64, error) {
	var last int64
	maxQuery := fmt.Sprintf("SELECT COALESCE(MAX(строка), 0) FROM %s WHERE parent_id = %s", table, db.dialect.Placeholder(1))
	if err := db.QueryRow(ctx, maxQuery, args[0]).Scan(&last); err != nil {
		return nil, 0, err
	}
	query := fmt.Sprintf("SELECT строка FROM %s WHERE %s ORDER BY строка", table, where)
	selected, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer selected.Close()
	var slots []int64
	for selected.Next() {
		var slot int64
		if err := selected.Scan(&slot); err != nil {
			return nil, 0, err
		}
		slots = append(slots, slot)
	}
	return slots, last, selected.Err()
}
