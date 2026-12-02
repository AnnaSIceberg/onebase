package ui

import (
	"context"
	"reflect"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

// A task write can safely advance another copy of the call form only across
// committed versions that came from the task. Knowledge of the old version
// alone is insufficient: the copy must carry the signed business digest.
const maxCallTaskWrites = 2048

type callTaskWrite struct {
	id                          uuid.UUID
	beforeVersion, afterVersion int64
	beforeDigest, afterDigest   string
	fields                      []string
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

func (h *callTaskWriteHistory) fieldsSince(id uuid.UUID, expected, version int64, digest string, accepts func(string) bool) map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := make(map[string]bool)
	for i := len(h.writes); i > 0; i-- {
		entry := h.writes[(h.next+i-1)%len(h.writes)]
		if entry.id != id || entry.beforeVersion < expected || entry.afterVersion > version || entry.afterDigest != digest {
			continue
		}
		for _, name := range entry.fields {
			changed[name] = true
		}
		if accepts(entry.beforeDigest) {
			return changed
		}
		version, digest = entry.beforeVersion, entry.beforeDigest
	}
	return nil
}

func (m *callFormMerge) taskFieldsSince(expected int64, current map[string]any, digest string) map[string]bool {
	if hasBidReceipt(m.entity) {
		return nil
	}
	return m.server.callTaskWrites.fieldsSince(m.id, expected, persistedEntityVersion(current), digest,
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
	}
	a, b := newCIIndex(before, equalFoldKey), newCIIndex(after, equalFoldKey)
	for _, field := range m.entity.Fields {
		if isIntegrationFormField(m.entity, field.Name) {
			continue
		}
		_, old, _ := ciGet(before, a, field.Name)
		_, current, _ := ciGet(after, b, field.Name)
		if !reflect.DeepEqual(old, current) {
			write.fields = append(write.fields, strings.ToLower(field.Name))
		}
	}
	return write
}

// Use the task's stored field values when saving another copy. Edits to
// unrelated form fields are still submitted through the normal write path.
func keepTaskFields(entity *metadata.Entity, current, fields map[string]any, changed map[string]bool, keep func(string) bool, taskWrite bool) {
	storedKeys, fieldKeys := newCIIndex(current, equalFoldKey), newCIIndex(fields, equalFoldKey)
	for _, field := range entity.Fields {
		if !changed[strings.ToLower(field.Name)] || (taskWrite && keep != nil && keep(field.Name)) {
			continue
		}
		_, value, exists := ciGet(current, storedKeys, field.Name)
		if !exists {
			continue
		}
		key, _, exists := ciGet(fields, fieldKeys, field.Name)
		if !exists {
			key = field.Name
		}
		fields[key] = normalizeRestoredValue(field, value)
	}
}
