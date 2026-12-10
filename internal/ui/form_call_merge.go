package ui

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/entityservice"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

const callFormProofField = "_ob_call_business"

func hasBidReceipt(entity *metadata.Entity) bool {
	return entity != nil && strings.EqualFold(entity.Name, "А_Заявка")
}

func isIntegrationFormField(entity *metadata.Entity, name string) bool {
	name = strings.ToLower(name)
	if hasBidReceipt(entity) {
		switch name {
		case "номерв1с", "ссылкав1с", "ошибкавыгрузкив1с", "итогприёмав1с",
			"идзаданияприёмав1с", "идпопыткиприёмав1с":
			return true
		default:
			return false
		}
	}
	switch name {
	case "состояние", "времязавершения", "длительность", "тарифныесекунды", "исход",
		"номерв1с", "ссылкав1с", "ошибкавыгрузкив1с", "идзаписи",
		"переведённа", "стадиязавершения", "причиназавершения", "результатamd",
		"времяначала", "времяответа", "идканала", "науфон_имяфайла":
		return true
	default:
		return false
	}
}

// A receipt is a full DSL write. These derived fields are recalculated
// by the call's OnWrite and do not belong to an operator's draft.
func preserveCallField(entity *metadata.Entity, name string) bool {
	if isIntegrationFormField(entity, name) {
		return true
	}
	if hasBidReceipt(entity) {
		return false
	}
	switch strings.ToLower(name) {
	case "представление", "короткийномер", "линиявнеотчетарекламы":
		return true
	}
	return false
}

// These operator forms have asynchronous writers for a fixed set of fields.
// Table parts and posting state use the same baseline as the header.
func operatorFormWithIntegrationFields(ctx context.Context, entity *metadata.Entity) bool {
	if entity == nil || entity.Kind != metadata.KindDocument || entity.Posting ||
		(!strings.EqualFold(entity.Name, "А_Звонок") && !hasBidReceipt(entity)) {
		return false
	}
	user := auth.UserFromContext(ctx)
	if user == nil || user.IsAdmin {
		return false
	}
	for _, role := range user.Roles {
		if strings.EqualFold(role.Name, "ОператорКЦ") || strings.EqualFold(role.Name, "ОператорМессенджера") {
			return true
		}
	}
	return false
}

func callBusinessDigest(entity *metadata.Entity, row map[string]any, tables map[string][]map[string]any) (string, bool) {
	if persistedEntityVersion(row) < 1 || len(tables) != len(entity.TableParts) {
		return "", false
	}
	values := map[string]any{"posted": asBool(row["posted"]), "deletion_mark": asBool(row["deletion_mark"])}
	index := newCIIndex(row, equalFoldKey)
	for _, field := range entity.Fields {
		if !isIntegrationFormField(entity, field.Name) {
			_, value, _ := ciGet(row, index, field.Name)
			values[field.Name] = value
		}
	}
	data, err := json.Marshal([]any{values, tables})
	if err != nil {
		return "", false
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), true
}

func (s *Server) storedCallDigest(ctx context.Context, entity *metadata.Entity, id uuid.UUID, row map[string]any) (string, bool) {
	return callBusinessDigest(entity, row, s.storedCallTables(ctx, entity, id))
}

func (s *Server) storedCallTables(ctx context.Context, entity *metadata.Entity, id uuid.UUID) map[string][]map[string]any {
	tables := make(map[string][]map[string]any, len(entity.TableParts))
	for _, table := range entity.TableParts {
		rows, err := s.store.GetTablePartRows(ctx, entity.Name, table.Name, id, table)
		if err != nil {
			return nil
		}
		tables[table.Name] = rows
	}
	return tables
}

// The browser may carry the proof, but cannot select the baseline fields or
// reuse a proof from another document, revision, account or login session.
func (s *Server) callFormProof(r *http.Request, id uuid.UUID, version int64, digest string) string {
	owner, ok := concealOwner(r)
	if !ok {
		return ""
	}
	mac := hmac.New(sha256.New, s.formIdleKey())
	mac.Write([]byte("onebase.operator-call.v1"))
	mac.Write(owner[:])
	for _, value := range []string{id.String(), strconv.FormatInt(version, 10), digest} {
		writeFormCloseFingerprintString(mac, value)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

type callFormMerge struct {
	server   *Server
	request  *http.Request
	entity   *metadata.Entity
	id       uuid.UUID
	proof    string
	expected int64

	opening      callFieldSnapshot
	savedFields  callFieldSnapshot
	savedDigest  string
	savedVersion int64

	closeAttempt      bool
	beforeClose       map[string]any
	beforeCloseDigest string
}

func (s *Server) prepareCallFormMerge(r *http.Request, entity *metadata.Entity, id uuid.UUID, version *int64) *callFormMerge {
	if !operatorFormWithIntegrationFields(r.Context(), entity) {
		return nil
	}
	merge := &callFormMerge{server: s, request: r, entity: entity, id: id}
	if version != nil && *version > 0 {
		proof := r.PostForm.Get(callFormProofField)
		merge.opening = s.readCallFieldSnapshot(r, entity, id, *version, proof)
		if len(proof) == sha256.Size*2 || merge.opening.digest != "" {
			merge.proof, merge.expected = proof, *version
		}
	}
	return merge
}

func mergeCallServiceFields(entity *metadata.Entity, current, fields map[string]any, keep func(string) bool, rejectChangedAssignment bool) error {
	storedKeys := newCIIndex(current, equalFoldKey)
	fieldKeys := newCIIndex(fields, equalFoldKey)
	for _, field := range entity.Fields {
		if !preserveCallField(entity, field.Name) {
			continue
		}
		_, value, exists := ciGet(current, storedKeys, field.Name)
		if !exists {
			continue
		}
		key, submitted, exists := ciGet(fields, fieldKeys, field.Name)
		if !exists {
			key = field.Name
		}
		if keep != nil && keep(field.Name) {
			if rejectChangedAssignment &&
				!reflect.DeepEqual(normalizeRestoredValue(field, submitted), normalizeRestoredValue(field, value)) {
				return storage.ErrVersionConflict
			}
			continue
		}
		fields[key] = normalizeRestoredValue(field, value)
	}
	return nil
}

// Reuse the transactional partial-update path. It reads under the recorder
// lock, sets CAS to that exact row and keeps the existing hooks and access checks.
func (m *callFormMerge) bind(req *entityservice.SaveRequest, keep func(string) bool, taskWrite bool) {
	if m == nil {
		return
	}
	var beforeTask map[string]any
	var beforeTaskDigest string
	if !req.IsNew && req.ExpectedVersion != nil {
		expected := *req.ExpectedVersion
		req.ExpectedVersion = nil
		req.MergeExistingFields = true
		req.PreparePartialUpdate = func(ctx context.Context, current, fields map[string]any) error {
			// Table parts can be updated without advancing the document revision.
			versionChanged := persistedEntityVersion(current) != expected
			if len(m.entity.TableParts) != 0 || versionChanged || taskWrite {
				tables := m.server.storedCallTables(ctx, m.entity, m.id)
				digest, ok := callBusinessDigest(m.entity, current, tables)
				if !ok {
					return storage.ErrVersionConflict
				}
				if !m.accepts(expected, digest) {
					baseline := m.opening
					if expected == m.savedVersion {
						baseline = m.savedFields
					} else if expected != m.expected {
						baseline = callFieldSnapshot{}
					}
					if !m.server.reconcileCallFields(m.entity, m.id, baseline, current, fields, tables, req.TablePartRows) {
						changed := m.taskFieldsSince(expected, current, digest)
						if len(changed) == 0 || !m.keepTaskFields(current, fields, changed, keep, taskWrite) {
							return storage.ErrVersionConflict
						}
					}
				}
				if taskWrite {
					beforeTask, beforeTaskDigest = current, digest
				}
				if m.closeAttempt && m.beforeClose == nil &&
					m.server.callTaskWrites.hasTaskState(m.id, persistedEntityVersion(current), digest) {
					m.beforeClose, m.beforeCloseDigest = current, digest
				}
			}
			// A stale command cannot start another 1C attempt over a newer receipt.
			if err := mergeCallServiceFields(m.entity, current, fields, keep, hasBidReceipt(m.entity) && versionChanged); err != nil {
				return err
			}
			if err := m.server.checkDSLRowAccess(ctx, m.entity, "write", m.id, fields); err != nil {
				return errSubmitRowAccessDenied
			}
			return nil
		}
	}
	final := req.FinalPreflight
	req.FinalPreflight = func(ctx context.Context, obj *runtime.Object) error {
		if final != nil {
			if err := final(ctx, obj); err != nil {
				return err
			}
		}
		row, err := m.server.store.GetByID(ctx, m.entity.Name, m.id, m.entity)
		if err != nil {
			return err
		}
		tables := m.server.storedCallTables(ctx, m.entity, m.id)
		digest, _ := callBusinessDigest(m.entity, row, tables)
		snapshot := m.server.newCallFieldSnapshot(m.entity, m.id, row, tables, digest)
		version := persistedEntityVersion(row)
		var taskCommit callTaskWrite
		if beforeTask != nil && beforeTaskDigest != digest && digest != "" {
			taskCommit = m.makeTaskWrite(ctx, beforeTask, beforeTaskDigest, row, digest)
		}
		storage.DeferUntilTxCommit(ctx, func() {
			m.savedFields, m.savedDigest, m.savedVersion = snapshot, digest, version
			m.server.callTaskWrites.add(taskCommit)
		})
		return nil
	}
}

func (m *callFormMerge) accepts(version int64, digest string) bool {
	if m == nil {
		return false
	}
	if m.savedDigest != "" && version == m.savedVersion {
		return digest == m.savedDigest
	}
	if version != m.expected {
		return false
	}
	if m.opening.digest != "" {
		return hmac.Equal([]byte(m.opening.digest), []byte(m.server.callSnapshotDigest(m.id, digest)))
	}
	proof := m.server.callFormProof(m.request, m.id, version, digest)
	return proof != "" && hmac.Equal([]byte(m.proof), []byte(proof))
}

func (m *callFormMerge) acceptsCommitted(ctx context.Context, row map[string]any, allowTaskWrites bool) bool {
	if m == nil || m.savedDigest == "" {
		return false
	}
	tables := m.server.storedCallTables(ctx, m.entity, m.id)
	digest, ok := callBusinessDigest(m.entity, row, tables)
	if !ok {
		return false
	}
	if digest != m.savedDigest {
		if !allowTaskWrites || hasBidReceipt(m.entity) || len(m.server.callTaskWrites.fieldsSince(m.id, m.savedVersion,
			persistedEntityVersion(row), digest, false, func(d string) bool { return d == m.savedDigest })) == 0 {
			return false
		}
		m.savedFields = m.server.newCallFieldSnapshot(m.entity, m.id, row, tables, digest)
		m.savedDigest = digest
	}
	m.savedVersion = persistedEntityVersion(row)
	return true
}

func (m *callFormMerge) acceptsClosingCommit(ctx context.Context, row map[string]any) bool {
	if m == nil {
		return false
	}
	if m.savedDigest != "" {
		return m.acceptsCommitted(ctx, row, false)
	}

	// A programmatic close can persist only through a separately loaded DSL
	// object (for example, when it applies a 1C receipt). In that case the
	// form never registered a save. Renew its proof only if the signed opening
	// snapshot still matches the authoritative business fields and table parts.
	if len(m.opening.tags) == 0 {
		return false
	}
	tables := m.server.storedCallTables(ctx, m.entity, m.id)
	digest, ok := callBusinessDigest(m.entity, row, tables)
	if !ok {
		return false
	}
	snapshot := m.server.newCallFieldSnapshot(m.entity, m.id, row, tables, digest)
	if !bytes.Equal(snapshot.tags, m.opening.tags) {
		return false
	}
	m.savedFields, m.savedDigest, m.savedVersion = snapshot, digest, persistedEntityVersion(row)
	return true
}

func (m *callFormMerge) nextProof(version int64) string {
	if m == nil || m.savedDigest == "" || m.savedVersion != version {
		return ""
	}
	if m.savedFields.digest == m.savedDigest {
		return m.server.signCallFieldSnapshot(m.request, m.id, version, m.savedFields)
	}
	return m.server.callFormProof(m.request, m.id, version, m.savedDigest)
}

// A loaded DSL object in the same form can also age while waiting for
// 1C. Its server-side snapshot supplies the baseline without a browser proof.
func (w *docWriter) rebaseLoadedCall(ctx context.Context) (*int64, error) {
	expected := w.expectedVersion
	if w.callBaseline == nil || expected == nil {
		return expected, nil
	}
	current, err := w.s.store.GetByID(ctx, w.entity.Name, w.obj.ID, w.entity)
	if err != nil {
		return nil, err
	}
	version := persistedEntityVersion(current)
	if version == *expected && len(w.entity.TableParts) == 0 {
		return expected, nil
	}
	tables := w.s.storedCallTables(ctx, w.entity, w.obj.ID)
	digest, ok := callBusinessDigest(w.entity, current, tables)
	if !ok || (w.callSnapshot.digest != digest &&
		!w.s.reconcileCallFields(w.entity, w.obj.ID, w.callSnapshot, current, w.obj.Fields, tables, w.obj.TablePartRows)) {
		return nil, storage.ErrVersionConflict
	}
	err = mergeCallServiceFields(w.entity, current, w.obj.Fields, func(name string) bool {
		if !w.assigned[strings.ToLower(name)] {
			return false
		}
		if hasBidReceipt(w.entity) {
			return true
		}
		before, _ := maskCIKeyValue(w.callBaseline, name)
		after, _ := maskCIKeyValue(current, name)
		return reflect.DeepEqual(before, after)
	}, hasBidReceipt(w.entity))
	if err != nil {
		return nil, err
	}
	return &version, nil
}

type operatorCallFormKey struct{}
