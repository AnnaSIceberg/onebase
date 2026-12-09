package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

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
	if err == nil {
		db.rememberRowWriteOwner(ctx, entityName, id)
	}
	return err == nil, err
}

// RowWriteOwner identifies a known application writer. A lock from another
// process or SQL connection may have no corresponding application identity.
type RowWriteOwner struct {
	User    string
	Address string
	Since   time.Time
}

type rowWriteActorContextKey struct{}

func WithRowWriteActor(ctx context.Context, fullName, login, remoteAddr string) context.Context {
	name := strings.TrimSpace(fullName)
	if name == "" {
		name = login
	}
	host, _, _ := net.SplitHostPort(remoteAddr)
	if host == "" {
		host = remoteAddr
	}
	var address string
	if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() {
		address = ip.String()
	}
	return context.WithValue(ctx, rowWriteActorContextKey{}, RowWriteOwner{User: name, Address: address})
}

type trackedRowWrite struct {
	owner RowWriteOwner
	hooks *txHooks
}

type rowWriteKey struct {
	table string
	id    uuid.UUID
}

func (db *DB) rememberRowWriteOwner(ctx context.Context, entityName string, id uuid.UUID) {
	actor, _ := ctx.Value(rowWriteActorContextKey{}).(RowWriteOwner)
	hooks := txHooksFromContext(ctx)
	if !db.IsPostgres() || hooks == nil || actor.User == "" {
		return
	}
	key := rowWriteKey{metadata.TableName(entityName), id}
	if existing, ok := db.rowWriteOwners.Load(key); ok && existing.(*trackedRowWrite).hooks == hooks {
		return
	}
	actor.Since = time.Now()
	entry := &trackedRowWrite{owner: actor, hooks: hooks}
	db.rowWriteOwners.Store(key, entry)
	release := func() { db.rowWriteOwners.CompareAndDelete(key, entry) }
	DeferUntilTxCommit(ctx, release)
	DeferUntilTxRollback(ctx, release)
}

func (db *DB) RowWriteOwner(entityName string, id uuid.UUID) RowWriteOwner {
	if value, ok := db.rowWriteOwners.Load(rowWriteKey{metadata.TableName(entityName), id}); ok {
		return value.(*trackedRowWrite).owner
	}
	return RowWriteOwner{}
}
