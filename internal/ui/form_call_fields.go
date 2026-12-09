package ui

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

const callFieldProofPrefix = "v2."
const callFieldTagSize = 16

// The form carries only authenticated fingerprints of the opening values.
// Even low-entropy values, such as a phone number, cannot be recovered by
// testing guesses against the token without the server key.
type callFieldSnapshot struct {
	digest string
	tags   []byte
}

func (s *Server) newCallFieldSnapshot(entity *metadata.Entity, id uuid.UUID, row map[string]any, tables map[string][]map[string]any, digest string) callFieldSnapshot {
	snapshot := callFieldSnapshot{digest: digest}
	if digest == "" || hasBidReceipt(entity) {
		return snapshot
	}

	mac := s.callFieldMAC(id)
	index := newCIIndex(row, equalFoldKey)
	snapshot.tags = append(make([]byte, 0, 1+(len(entity.Fields)+len(entity.TableParts))*callFieldTagSize), callRecordFlags(row))
	for _, field := range entity.Fields {
		if preserveCallField(entity, field.Name) {
			continue
		}
		_, value, _ := ciGet(row, index, field.Name)
		tag := s.callFieldTag(mac, field, value)
		snapshot.tags = append(snapshot.tags, tag[:]...)
	}
	for _, table := range entity.TableParts {
		tag := s.callTableTag(mac, table, tables[table.Name])
		snapshot.tags = append(snapshot.tags, tag[:]...)
	}
	return snapshot
}

func (s *Server) callFieldMAC(id uuid.UUID) []byte {
	mac := hmac.New(sha256.New, s.formIdleKey())
	mac.Write([]byte("onebase.operator-call.fields"))
	mac.Write(id[:])
	return mac.Sum(nil)
}

func (s *Server) callFieldTag(key []byte, field metadata.Field, value any) [callFieldTagSize]byte {
	mac := hmac.New(sha256.New, key)
	writeFormCloseFingerprintString(mac, "field:"+field.Name)
	// Header dates are rendered to whole seconds in datetime-local controls.
	if field.Type == metadata.FieldTypeDate {
		if t, ok := dateCellInstant(value); ok {
			value = t.Truncate(time.Second)
		}
	}
	writeFormCloseFingerprintString(mac, tpCellNormStored(field, value, s.store.Dialect().Name()))
	return [callFieldTagSize]byte(mac.Sum(nil))
}

func (s *Server) callTableTag(key []byte, table metadata.TablePart, rows []map[string]any) [callFieldTagSize]byte {
	mac := hmac.New(sha256.New, key)
	writeFormCloseFingerprintString(mac, "table:"+table.Name)
	mac.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(rows))))
	for _, row := range rows {
		for _, field := range table.Fields {
			writeFormCloseFingerprintString(mac, tpCellNormStored(field, tpCellValue(row, field.Name), s.store.Dialect().Name()))
		}
	}
	return [callFieldTagSize]byte(mac.Sum(nil))
}

func callRecordFlags(row map[string]any) byte {
	var flags byte
	if asBool(row["posted"]) {
		flags |= 1
	}
	if asBool(row["deletion_mark"]) {
		flags |= 2
	}
	return flags
}

// The whole-record digest must be opaque as well as the individual fields.
func (s *Server) callSnapshotDigest(id uuid.UUID, digest string) string {
	mac := hmac.New(sha256.New, s.callFieldMAC(id))
	writeFormCloseFingerprintString(mac, "business")
	writeFormCloseFingerprintString(mac, digest)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) signCallFieldSnapshot(r *http.Request, id uuid.UUID, version int64, snapshot callFieldSnapshot) string {
	if len(snapshot.tags) == 0 {
		return s.callFormProof(r, id, version, snapshot.digest)
	}
	body := callFieldProofPrefix + s.callSnapshotDigest(id, snapshot.digest) + "." + base64.RawURLEncoding.EncodeToString(snapshot.tags)
	signature := s.callFormProof(r, id, version, body)
	if signature == "" {
		return ""
	}
	return body + "." + signature
}

func (s *Server) readCallFieldSnapshot(r *http.Request, entity *metadata.Entity, id uuid.UUID, version int64, proof string) callFieldSnapshot {
	if hasBidReceipt(entity) {
		return callFieldSnapshot{}
	}
	const digestLength = 2 * sha256.Size
	maxTagBytes := 1 + (len(entity.Fields)+len(entity.TableParts))*callFieldTagSize
	maxProofLength := len(callFieldProofPrefix) + digestLength + 1 + base64.RawURLEncoding.EncodedLen(maxTagBytes) + 1 + digestLength
	if len(proof) > maxProofLength || !strings.HasPrefix(proof, callFieldProofPrefix) {
		return callFieldSnapshot{}
	}
	body, signature, ok := strings.Cut(strings.TrimPrefix(proof, callFieldProofPrefix), ".")
	encoded, signature, signed := strings.Cut(signature, ".")
	if !ok || !signed || len(body) != digestLength || len(signature) != digestLength {
		return callFieldSnapshot{}
	}
	want := s.callFormProof(r, id, version, callFieldProofPrefix+body+"."+encoded)
	if want == "" || !hmac.Equal([]byte(signature), []byte(want)) {
		return callFieldSnapshot{}
	}
	tags, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(tags) == 0 {
		return callFieldSnapshot{}
	}
	return callFieldSnapshot{digest: body, tags: tags}
}

// Reconcile business edits with the row and table parts seen under the write
// lock. Preserve remote edits to fields the browser left as opened. Apply no
// changes to the draft until all fields have passed the comparison.
func (s *Server) reconcileCallFields(entity *metadata.Entity, id uuid.UUID, baseline callFieldSnapshot, current, fields map[string]any, currentTables, submittedTables map[string][]map[string]any) bool {
	tagCount := len(entity.TableParts)
	for _, field := range entity.Fields {
		if !preserveCallField(entity, field.Name) {
			tagCount++
		}
	}
	if len(baseline.tags) != 1+tagCount*callFieldTagSize || baseline.tags[0] != callRecordFlags(current) {
		return false
	}

	mac := s.callFieldMAC(id)
	tags := baseline.tags[1:]
	storedKeys, fieldKeys := newCIIndex(current, equalFoldKey), newCIIndex(fields, equalFoldKey)
	preserveFields := make(map[string]any)
	for _, field := range entity.Fields {
		if preserveCallField(entity, field.Name) {
			continue
		}
		before := [callFieldTagSize]byte(tags)
		tags = tags[callFieldTagSize:]
		_, stored, exists := ciGet(current, storedKeys, field.Name)
		after := s.callFieldTag(mac, field, stored)
		if after == before {
			continue
		}
		key, value, supplied := ciGet(fields, fieldKeys, field.Name)
		if !supplied {
			// Partial handler writes inherit unassigned fields from storage.
			continue
		}
		submitted := s.callFieldTag(mac, field, value)
		if !exists || (submitted != before && submitted != after) {
			return false
		}
		preserveFields[key] = normalizeRestoredValue(field, stored)
	}

	preserveTables := make(map[string][]map[string]any)
	for _, table := range entity.TableParts {
		before := [callFieldTagSize]byte(tags)
		tags = tags[callFieldTagSize:]
		stored := currentTables[table.Name]
		after := s.callTableTag(mac, table, stored)
		rows, supplied := submittedTables[table.Name]
		if !supplied || after == before {
			continue
		}
		submitted := s.callTableTag(mac, table, rows)
		if submitted != before && submitted != after {
			return false
		}
		preserveTables[table.Name] = stored
	}
	for name, value := range preserveFields {
		fields[name] = value
	}
	for name, rows := range preserveTables {
		submittedTables[name] = rows
	}
	return true
}
