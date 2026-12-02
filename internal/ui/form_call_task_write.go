package ui

import (
	"context"
	"crypto/sha256"
	"reflect"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
)

// A task write can safely advance another copy of the call form only across
// committed versions that came from the task. Knowledge of the old version
// alone is insufficient: the copy must carry the signed business digest.
const maxCallTaskWrites = 2048

type callTaskWrite struct {
	id                          uuid.UUID
	beforeVersion, afterVersion int64
	beforeDigest, afterDigest   string
	fields                      map[string][sha256.Size]byte
	closed                      bool
}

type callTaskWriteHistory struct {
	mu     sync.Mutex
	writes []callTaskWrite
	next   int
}

func (h *callTaskWriteHistory) add(write callTaskWrite) {
	if len(write.fields) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.writes) == maxCallTaskWrites {
		h.writes[h.next] = write
	} else {
		h.writes = append(h.writes, write)
	}
	h.next = (h.next + 1) % maxCallTaskWrites
}

func (h *callTaskWriteHistory) fieldsSince(id uuid.UUID, expected, version int64, digest string, duplicateClose bool, accepts func(string) bool) map[string][sha256.Size]byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := make(map[string][sha256.Size]byte)
	matchedClose := false
	for i := len(h.writes); i > 0; i-- {
		entry := h.writes[(h.next+i-1)%len(h.writes)]
		if entry.id != id || entry.beforeVersion < expected || entry.afterVersion > version || entry.afterDigest != digest ||
			(entry.closed && (!duplicateClose || matchedClose)) || (duplicateClose && !matchedClose && !entry.closed) {
			continue
		}
		matchedClose = matchedClose || entry.closed
		for name, prior := range entry.fields {
			changed[name] = prior
		}
		if accepts(entry.beforeDigest) {
			return changed
		}
		version, digest = entry.beforeVersion, entry.beforeDigest
	}
	return nil
}

func (m *callFormMerge) taskFieldsSince(expected int64, current map[string]any, digest string) map[string][sha256.Size]byte {
	if hasBidReceipt(m.entity) {
		return nil
	}
	return m.server.callTaskWrites.fieldsSince(m.id, expected, persistedEntityVersion(current), digest, false,
		func(previous string) bool { return m.accepts(expected, previous) })
}

func (m *callFormMerge) makeTaskWrite(ctx context.Context, before map[string]any, beforeDigest string, after map[string]any, afterDigest string) callTaskWrite {
	// A restoration of the previous header must also reproduce its digest
	// using the current table parts. Do not reconcile unrelated table changes.
	oldHeaderDigest, ok := m.server.storedCallDigest(ctx, m.entity, m.id, before)
	if !ok || oldHeaderDigest != beforeDigest ||
		asBool(before["posted"]) != asBool(after["posted"]) ||
		asBool(before["deletion_mark"]) != asBool(after["deletion_mark"]) {
		return callTaskWrite{}
	}
	write := callTaskWrite{
		id:            m.id,
		beforeVersion: persistedEntityVersion(before), afterVersion: persistedEntityVersion(after),
		beforeDigest: beforeDigest, afterDigest: afterDigest,
		fields: make(map[string][sha256.Size]byte),
	}
	a, b := newCIIndex(before, equalFoldKey), newCIIndex(after, equalFoldKey)
	for _, field := range m.entity.Fields {
		if isIntegrationFormField(m.entity, field.Name) {
			continue
		}
		_, old, _ := ciGet(before, a, field.Name)
		_, current, _ := ciGet(after, b, field.Name)
		if !reflect.DeepEqual(old, current) {
			write.fields[strings.ToLower(field.Name)] = sha256.Sum256([]byte(tpCellNormStored(field, old, m.server.store.Dialect().Name())))
		}
	}
	return write
}

// Merge stale representations of task fields. A genuinely different
// edit to the same field remains a conflict; unrelated draft fields stay put.
func (m *callFormMerge) keepTaskFields(current, fields map[string]any, changed map[string][sha256.Size]byte, keep func(string) bool, taskWrite bool) bool {
	dialect := m.server.store.Dialect().Name()
	storedKeys, fieldKeys := newCIIndex(current, equalFoldKey), newCIIndex(fields, equalFoldKey)
	for _, field := range m.entity.Fields {
		prior, changed := changed[strings.ToLower(field.Name)]
		if !changed || (taskWrite && keep != nil && keep(field.Name)) {
			continue
		}
		_, value, exists := ciGet(current, storedKeys, field.Name)
		if !exists {
			return false
		}
		key, submitted, exists := ciGet(fields, fieldKeys, field.Name)
		if exists {
			normalized := tpCellNormStored(field, submitted, dialect)
			if normalized != tpCellNormStored(field, value, dialect) && sha256.Sum256([]byte(normalized)) != prior {
				return false
			}
		} else {
			key = field.Name
		}
		fields[key] = normalizeRestoredValue(field, value)
	}
	return true
}

func (h *callTaskWriteHistory) hasTaskState(id uuid.UUID, version int64, digest string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, entry := range h.writes {
		if entry.id == id && !entry.closed && entry.afterVersion <= version && entry.afterDigest == digest {
			return true
		}
	}
	return false
}

// A second clean window may dismiss an already closed call as a no-op.
// Record only completed closes of a task state, and only if the close
// itself changed no business fields apart from the closed marker.
func (m *callFormMerge) rememberCompletedTaskClose(ctx context.Context, current map[string]any, version int64) {
	if m == nil || m.beforeClose == nil || persistedEntityVersion(current) != version {
		return
	}
	before, _ := maskCIKeyValue(m.beforeClose, "Блокировка")
	after, _ := maskCIKeyValue(current, "Блокировка")
	if asBool(before) || !asBool(after) {
		return
	}
	digest, ok := m.server.storedCallDigest(ctx, m.entity, m.id, current)
	if !ok || digest != m.savedDigest {
		return
	}
	entry := m.makeTaskWrite(ctx, m.beforeClose, m.beforeCloseDigest, current, digest)
	if len(entry.fields) == 0 {
		return
	}
	dialect := m.server.store.Dialect().Name()
	a, b := newCIIndex(m.beforeClose, equalFoldKey), newCIIndex(current, equalFoldKey)
	for _, field := range m.entity.Fields {
		if strings.EqualFold(field.Name, "Блокировка") || isIntegrationFormField(m.entity, field.Name) {
			continue
		}
		_, old, _ := ciGet(m.beforeClose, a, field.Name)
		_, value, _ := ciGet(current, b, field.Name)
		if tpCellNormStored(field, old, dialect) != tpCellNormStored(field, value, dialect) {
			return
		}
	}
	entry.closed = true
	m.server.callTaskWrites.add(entry)
}

func (m *callFormMerge) canRepeatTaskClose(ctx context.Context, form *metadata.FormModule, obj *runtime.Object) bool {
	if m == nil || !m.closeAttempt || m.proof == "" {
		return false
	}
	current, err := m.server.recordForRequest(ctx, m.entity, m.id)
	if err != nil {
		return false
	}
	version := persistedEntityVersion(current)
	locked, _ := maskCIKeyValue(current, "Блокировка")
	if version <= m.expected || !asBool(locked) {
		return false
	}
	digest, ok := m.server.storedCallDigest(ctx, m.entity, m.id, current)
	if !ok {
		return false
	}
	changed := m.server.callTaskWrites.fieldsSince(m.id, m.expected, version, digest, true,
		func(previous string) bool { return m.accepts(m.expected, previous) })
	if len(changed) == 0 {
		return false
	}
	submitted := *obj
	submitted.Fields = cloneRecord(obj.Fields)
	if !m.keepTaskFields(current, submitted.Fields, changed, nil, false) {
		return false
	}
	if err := mergeCallServiceFields(m.entity, current, submitted.Fields, nil, false); err != nil {
		return false
	}
	return m.server.managedCloseStateDirtyReason(ctx, m.entity, form, &submitted,
		snapshotFieldValues(submitted.Fields), submitted.TablePartRows, nil) == ""
}
