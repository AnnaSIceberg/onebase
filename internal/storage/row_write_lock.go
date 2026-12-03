package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// TryLockRowForWrite reserves an existing row until the current transaction
// ends. PostgreSQL skips rows held by another writer without aborting the
// transaction. SQLite uses its normal transaction and optimistic version.
func (db *DB) TryLockRowForWrite(ctx context.Context, entityName string, id uuid.UUID) (bool, error) {
	if !HasTx(ctx) {
		return false, errors.New("проверка блокировки записи требует активной транзакции")
	}
	if !db.IsPostgres() {
		return true, nil
	}

	query := fmt.Sprintf("SELECT 1 FROM %s WHERE id = $1 FOR UPDATE SKIP LOCKED", metadata.TableName(entityName))
	var found int
	err := db.QueryRow(ctx, query, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
