package ui

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
)

const managedFormInstanceHeader = "X-OneBase-Form-Instance"
const managedFormInstanceTTL = 2 * time.Hour

func (s *Server) issueManagedFormInstance(r *http.Request, data map[string]any) {
	if _, issued := data["FormInstance"]; issued {
		return
	}
	form, _ := data["Form"].(*metadata.FormModule)
	if form == nil || (!form.InstanceContext && form.SavedPhoneMatch == nil) {
		return
	}
	schema, _ := data["FormCloseSchema"].(string)
	var scope string
	if processor, _ := data["IsProcessor"].(bool); processor {
		scope = r.URL.Query().Get(resultContextQuery)
	} else if isNew, _ := data["IsNew"].(bool); !isNew {
		scope = fmt.Sprint(data["ID"])
	}
	if token := s.newManagedFormInstance(r, schema, scope, time.Now()); token != "" {
		data["FormInstance"] = token
		if form.InstanceContext && form.RetainInstanceOnReload {
			data["FormInstanceReloadScope"] = s.managedFormInstanceSignature(r, schema, "", "reload-scope")
		}
		entity, _ := data["Entity"].(*metadata.Entity)
		nonce, _, _ := strings.Cut(token, ".")
		if s.bindFormOpenContext(r, entity, scope, nonce, s.concealNow()) || entity != nil && form.InstanceContext {
			data["FormOpeningInstanceField"] = entityFormServiceFieldNames(entity, form)[formOpenInstanceField]
		}
	}
}

func (s *Server) newManagedFormInstance(r *http.Request, schema, scope string, now time.Time) string {
	nonce := uuid.NewString()
	if r.Method == http.MethodGet && r.URL.Query().Has(formOpenSavedPhoneQuery) {
		nonce = savedPhoneOpeningInstancePrefix + nonce
	}
	return s.signManagedFormInstance(r, schema, scope, nonce, strconv.FormatInt(now.Add(managedFormInstanceTTL).Unix(), 10))
}

func (s *Server) signManagedFormInstance(r *http.Request, schema, scope, nonce, expiry string) string {
	return s.signManagedFormInstanceWithOrigin(r, schema, scope, nonce, expiry, false)
}

func managedFormInstanceProof(payload string, createdHere bool) string {
	if createdHere {
		return "created\x00" + payload
	}
	return payload
}

func (s *Server) signManagedFormInstanceWithOrigin(r *http.Request, schema, scope, nonce, expiry string, createdHere bool) string {
	payload := nonce + "." + expiry
	signature := s.managedFormInstanceSignature(r, schema, scope, managedFormInstanceProof(payload, createdHere))
	if signature == "" {
		return ""
	}
	return payload + "." + signature
}

func (s *Server) managedFormInstanceSignature(r *http.Request, schema, scope, payload string) string {
	if schema == "" || auth.UserFromContext(r.Context()) == nil {
		return ""
	}
	owner, hasSession := concealOwner(r)
	authorization, valid := formCloseAuthorizationFingerprint(r.Context())
	if !hasSession || !valid {
		return ""
	}
	mac := hmac.New(sha256.New, s.formIdleKey())
	mac.Write([]byte("onebase.managed-form-instance.v1\x00"))
	mac.Write(owner[:])
	mac.Write(authorization[:])
	for _, part := range []string{schema, scope, strconv.FormatUint(s.reg.Generation(), 10), payload} {
		writeFormCloseFingerprintString(mac, part)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) validManagedFormInstance(r *http.Request, scope, schema string) (nonce, expiry string) {
	return s.validManagedFormInstanceAt(r, scope, schema, time.Now())
}

func (s *Server) validManagedFormInstanceAt(r *http.Request, scope, schema string, now time.Time) (nonce, expiry string) {
	nonce, expiry, _ = s.managedFormInstanceOriginAt(r, scope, schema, now)
	return nonce, expiry
}

func (s *Server) managedFormInstanceOriginAt(r *http.Request, scope, schema string, now time.Time) (nonce, expiry string, createdHere bool) {
	tokens := r.Header.Values(managedFormInstanceHeader)
	if len(tokens) != 1 || len(tokens[0]) > 128 {
		return "", "", false
	}
	nonce, rest, ok := strings.Cut(tokens[0], ".")
	expiry, proof, hasProof := strings.Cut(rest, ".")
	expires, err := strconv.ParseInt(expiry, 10, 64)
	if !ok || !hasProof || err != nil || !now.Before(time.Unix(expires, 0)) {
		return "", "", false
	}
	payload := nonce + "." + expiry
	want := s.managedFormInstanceSignature(r, schema, scope, payload)
	if want != "" && hmac.Equal([]byte(want), []byte(proof)) {
		return nonce, expiry, false
	}
	if scope != "" {
		want = s.managedFormInstanceSignature(r, schema, scope, managedFormInstanceProof(payload, true))
		if want != "" && hmac.Equal([]byte(want), []byte(proof)) {
			return nonce, expiry, true
		}
	}
	return "", "", false
}

// Only opted-in forms renew a normal, unexpired instance on an accepted idle tick.
func (s *Server) renewManagedFormInstance(r *http.Request, form *metadata.FormModule, scope string, schema func() string, now time.Time) string {
	if form == nil || !form.InstanceContext || !form.RetainInstanceOnReload || r.Header.Get(managedFormInstanceHeader) == "" {
		return ""
	}
	formSchema := schema()
	nonce, expiry, createdHere := s.managedFormInstanceOriginAt(r, scope, formSchema, now)
	// The saved-phone opening context is a separate, time-limited authorization.
	if nonce == "" || strings.HasPrefix(nonce, savedPhoneOpeningInstancePrefix) {
		return ""
	}
	expires, _ := strconv.ParseInt(expiry, 10, 64)
	if time.Unix(expires, 0).Sub(now) > managedFormInstanceTTL/2 {
		return ""
	}
	return s.signManagedFormInstanceWithOrigin(r, formSchema, scope, nonce, strconv.FormatInt(now.Add(managedFormInstanceTTL).Unix(), 10), createdHere)
}

func (s *Server) managedFormInstanceBuiltin(r *http.Request, form *metadata.FormModule, scope string, schema func() string) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 0 {
			return nil, fmt.Errorf("ИдЭкземпляраФормы: аргументы не ожидаются")
		}
		if form == nil || !form.InstanceContext || r.Header.Get(managedFormInstanceHeader) == "" {
			return "", nil
		}
		// Only the signed nonce is an identity. The bearer never enters DSL.
		nonce, _ := s.validManagedFormInstance(r, scope, schema())
		return nonce, nil
	}
}

func (s *Server) managedFormCreatedRecordBuiltin(r *http.Request, form *metadata.FormModule, scope string, schema func() string) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 0 {
			return nil, fmt.Errorf("ФормаСоздалаТекущийОбъект: аргументы не ожидаются")
		}
		if form == nil || !form.InstanceContext || scope == "" || r.Header.Get(managedFormInstanceHeader) == "" {
			return false, nil
		}
		_, _, createdHere := s.managedFormInstanceOriginAt(r, scope, schema(), time.Now())
		return createdHere, nil
	}
}

type managedFormWriteOriginKey struct{}

type managedFormWriteOrigin struct {
	entity string
	id     uuid.UUID
}

// Keep the signed origin scoped to this record, including during nested writes.
func (s *Server) withManagedFormWriteOrigin(ctx context.Context, r *http.Request, entity *metadata.Entity, form *metadata.FormModule, id uuid.UUID) context.Context {
	if form == nil || !form.InstanceContext || id == uuid.Nil {
		return ctx
	}
	request := requestWithFormOpeningInstance(r, entity, form)
	_, _, createdHere := s.managedFormInstanceOriginAt(request, id.String(), entityFormCloseSchema(entity, form), time.Now())
	if !createdHere {
		return ctx
	}
	return context.WithValue(ctx, managedFormWriteOriginKey{}, managedFormWriteOrigin{entity: entity.Name, id: id})
}

func writeFromCreatingForm(ctx context.Context, entity string, id uuid.UUID) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 0 {
			return nil, fmt.Errorf("ФормаСоздалаТекущийОбъект: аргументы не ожидаются")
		}
		origin, ok := ctx.Value(managedFormWriteOriginKey{}).(managedFormWriteOrigin)
		return ok && origin.entity == entity && origin.id == id, nil
	}
}

// Only a confirmed insert can move a new form's existing identity to that row.
func (s *Server) rebindManagedFormInstance(r *http.Request, form *metadata.FormModule, savedID string, schema func() string) string {
	if form == nil || !form.InstanceContext || savedID == "" || r.Header.Get(managedFormInstanceHeader) == "" {
		return ""
	}
	if id, err := uuid.Parse(savedID); err != nil || id == uuid.Nil {
		return ""
	}
	formSchema := schema()
	nonce, expiry := s.validManagedFormInstance(r, "", formSchema)
	if nonce == "" {
		return ""
	}
	return s.signManagedFormInstanceWithOrigin(r, formSchema, savedID, nonce, expiry, true)
}
