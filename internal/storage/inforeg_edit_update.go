package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

var (
	ErrInfoRegEditUnavailable = errors.New("info register edit: record is unavailable")
	ErrInfoRegEditConflict    = errors.New("info register edit: record revision changed")
)

// InfoRegUpdateForEdit updates resources of one existing independent register
// record. It never writes a dimension or inserts a record. The caller must
// already hold a transaction scope, acquire the register write lock before
// checking the source and domain policy, enforce object and field permissions,
// and supply recordChange for audit/exchange. The callback runs in the same
// rollback scope as the UPDATE. filter is the
// effective SQL policy for the source and result. This API exposes raw internal
// records, so the caller still applies field masking before any disclosure.
func (db *DB) InfoRegUpdateForEdit(ctx context.Context, ir *metadata.InfoRegister,
	key InfoRegEditKey, expectedRevision string, resources map[string]any, filter *Predicate,
	recordChange func(context.Context, *InfoRegEditRecord, *InfoRegEditRecord) error) (*InfoRegEditRecord, error) {
	if !HasTx(ctx) {
		return nil, errors.New("info register edit requires an active transaction")
	}
	if revision, err := uuid.Parse(expectedRevision); err != nil || revision == uuid.Nil {
		return nil, errors.New("info register edit: invalid expected revision")
	}
	if recordChange == nil {
		return nil, errors.New("info register edit: audit callback is required")
	}
	if len(resources) == 0 {
		return nil, errors.New("info register edit: resources are required")
	}

	var updated *InfoRegEditRecord
	err := db.WithTxScope(ctx, func(txCtx context.Context) error {
		if ir == nil {
			return errors.New("info register edit: nil metadata")
		}
		if err := db.LockInfoRegisterForPolicyWrite(txCtx, ir); err != nil {
			return err
		}
		current, err := db.InfoRegReadForEdit(txCtx, ir, key, filter)
		if err != nil {
			return err
		}
		if current == nil {
			return ErrInfoRegEditUnavailable
		}
		if current.Revision != expectedRevision {
			return ErrInfoRegEditConflict
		}

		d := db.dialect
		var sets []string
		var args []any
		for _, field := range ir.Resources {
			value, provided := resources[field.Name]
			if !provided {
				continue
			}
			value, err = normalizeRegField(d, field, value)
			if err != nil {
				return fmt.Errorf("info register %s resource %s: %w", ir.Name, field.Name, err)
			}
			sets = append(sets, metadata.ColumnName(field)+" = "+d.Placeholder(len(args)+1))
			args = append(args, value)
		}
		if len(sets) != len(resources) {
			return errors.New("info register edit: only known resources may change")
		}
		revision, err := uuid.NewRandom()
		if err != nil {
			return fmt.Errorf("info register %s edit revision: %w", ir.Name, err)
		}
		sets = append(sets, "updated_at = "+d.Placeholder(len(args)+1),
			InfoRegEditRevisionColumn+" = "+d.Placeholder(len(args)+2))
		args = append(args, time.Now(), revision.String())

		where, whereArgs, err := db.infoRegEditWhere(txCtx, ir, current.Key, filter, len(args)+1)
		if err != nil {
			return err
		}
		args = append(args, whereArgs...)
		where = "(" + where + ") AND " + InfoRegEditRevisionColumn + " = " + d.Placeholder(len(args)+1)
		args = append(args, expectedRevision)
		q := "UPDATE " + metadata.InfoRegTableName(ir.Name) + " SET " + strings.Join(sets, ", ") + " WHERE " + where
		tag, err := db.Exec(txCtx, q, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected != 1 {
			return ErrInfoRegEditConflict
		}

		updated, err = db.InfoRegReadForEdit(txCtx, ir, current.Key, filter)
		if err != nil {
			return err
		}
		if updated == nil {
			return ErrInfoRegEditUnavailable
		}
		if updated.Revision != revision.String() {
			return ErrInfoRegEditConflict
		}
		return recordChange(txCtx, current, updated)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
