package storage

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// ReplaceVisibleTablePartRows saves the order submitted by the actor. Rows
// outside the reference filter keep their stored identity and position. The
// caller updates the parent in the same transaction before replacing rows.
func (db *DB) ReplaceVisibleTablePartRows(ctx context.Context, entityName string, parentID uuid.UUID,
	rows []map[string]any, tp metadata.TablePart, visible *Predicate) error {
	if !HasTx(ctx) || visible == nil {
		return fmt.Errorf("scoped table part replacement requires a transaction and a scope")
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
		return fmt.Errorf("%s: значение ссылки строки недоступно", tp.Name)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		value, _ := canonicalFieldValue(row, reference.Name)
		ref, ok := parseAnyUUID(value)
		if !ok || ref == uuid.Nil {
			return fmt.Errorf("%s, строка %d: укажите доступное значение ссылки", tp.Name, i+1)
		}
		ids[i] = ref
	}
	allowed, err := db.GetByIDsFiltered(ctx, visible.RefEntity, ids, visible.RefPredicate)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if _, found := allowed[id.String()]; !found {
			return fmt.Errorf("%s, строка %d: значение ссылки строки недоступно", tp.Name, i+1)
		}
	}
	return db.replaceTablePartRows(ctx, entityName, tp.Name, parentID, rows, tp, true, visible)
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
