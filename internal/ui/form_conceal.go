package ui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

const concealTTL = 10 * time.Minute

// Retain only instance metadata after a grant expires so a successful handler
// can authorize again. This lifetime never extends a disclosure grant.
const concealInstanceTTL = 24 * time.Hour
const concealSessionLimit = 128
const concealServerLimit = 2048
const concealHeader = "X-OneBase-Conceal-Context"
const concealQuery = "_ob_conceal"

type concealInstance struct {
	owner         [32]byte
	authorization [32]byte
	generation    uint64
	store         *storage.DB
	entity        *metadata.Entity
	form          *metadata.FormModule
	schema        string
	object        string // empty means this exact, separately identified unsaved form
	expires       time.Time
	grants        map[string]time.Time // field names only; no secret values or replay bodies
}

type concealRequestKey struct{}
type concealRequest struct {
	server          *Server
	request         *http.Request
	entity          *metadata.Entity
	close           *formCloseInvocation
	native          bool
	audited         map[string]bool
	schemaForm      *metadata.FormModule
	schema          string
	releaseDocument func()
}

// The registry lock protects only map access and expiry metadata. Serialize
// revocation and disclosure per session, including reload and error renders.
// Existing records additionally serialize by ID, even across sessions.
// Always take the session first; never wait for either gate under concealMu.
type concealKey struct {
	owner    [32]byte
	document uuid.UUID
}
type concealGate struct {
	mu   sync.Mutex
	refs int
}

func (s *Server) lockConceal(ctx context.Context, key concealKey) func() {
	endWait := serverTimingSpan(ctx, "concealWait")
	s.concealMu.Lock()
	if s.concealGates == nil {
		s.concealGates = make(map[concealKey]*concealGate)
	}
	gate := s.concealGates[key]
	if gate == nil {
		gate = &concealGate{}
		s.concealGates[key] = gate
	}
	gate.refs++
	s.concealMu.Unlock()
	gate.mu.Lock()
	endWait()
	return func() {
		gate.mu.Unlock()
		s.concealMu.Lock()
		gate.refs--
		if gate.refs == 0 {
			delete(s.concealGates, key)
		}
		s.concealMu.Unlock()
	}
}

func (s *Server) lockConcealDocument(r *http.Request, id uuid.UUID) {
	cr, _ := r.Context().Value(concealRequestKey{}).(*concealRequest)
	if cr != nil && id != uuid.Nil && cr.releaseDocument == nil {
		cr.releaseDocument = s.lockConceal(r.Context(), concealKey{document: id})
	}
}

func (s *Server) removeConceal(token string, owner [32]byte) {
	s.concealMu.Lock()
	defer s.concealMu.Unlock()
	if e := s.concealInstances[token]; e != nil && e.owner == owner {
		delete(s.concealInstances, token)
	}
}

func (s *Server) beginConcealRequest(r *http.Request, entity *metadata.Entity, native bool, close *formCloseInvocation) (*http.Request, func()) {
	has := false
	for _, form := range entity.Forms {
		if len(concealedFormFields(form)) > 0 {
			has = true
			break
		}
	}
	if !has {
		return r, func() {}
	}
	owner, ownerOK := concealOwner(r)
	unlock := s.lockConceal(r.Context(), concealKey{owner: owner})
	endHold := serverTimingSpan(r.Context(), "concealHold")
	handedOff := false
	defer func() {
		if !handedOff {
			unlock()
			endHold()
		}
	}()
	cr := &concealRequest{server: s, entity: entity, native: native, close: close}
	r = r.WithContext(context.WithValue(r.Context(), concealRequestKey{}, cr))
	cr.request = r
	// Permission/configuration changes invalidate old authority even when the
	// normal route subsequently rejects this request before parsing its body.
	authz, authzOK := formCloseAuthorizationFingerprint(r.Context())
	generation := s.reg.Generation()
	token := cr.token()
	s.concealMu.Lock()
	for token, e := range s.concealInstances {
		if ownerOK && e.owner == owner && (e.authorization != authz || !authzOK || e.generation != generation) {
			delete(s.concealInstances, token)
		}
	}
	e := s.concealInstances[token]
	s.concealMu.Unlock()
	if e != nil && ownerOK && e.owner == owner && e.entity == entity && e.object != "" {
		id, err := uuid.Parse(e.object)
		allowed := false
		if err == nil && s.can(r, string(entity.Kind), entity.Name, "read") {
			allowed, err = s.rowAllowsIDResult(r.Context(), entity, "read", id)
		}
		if err != nil || !allowed {
			s.removeConceal(token, owner)
		}
	}
	handedOff = true
	return r, func() {
		if close != nil && !close.cancelled && ownerOK {
			s.removeConceal(token, owner)
		}
		if cr.releaseDocument != nil {
			cr.releaseDocument()
		}
		unlock()
		endHold()
	}
}

func concealOwner(r *http.Request) ([32]byte, bool) {
	cookie, err := r.Cookie("onebase_session")
	principal := "open"
	if u := auth.UserFromContext(r.Context()); u != nil {
		principal = u.ID + "\x00" + u.Login
		if err != nil || cookie.Value == "" {
			return [32]byte{}, false
		}
	}
	if err != nil || cookie.Value == "" {
		cookie, err = r.Cookie("onebase_conceal_session")
	}
	if err != nil || cookie.Value == "" {
		return [32]byte{}, false
	}
	return sha256.Sum256([]byte(principal + "\x00" + cookie.Value)), true
}

func (s *Server) concealNow() time.Time {
	if s.concealClock != nil {
		return s.concealClock()
	}
	return time.Now()
}

func (cr *concealRequest) token() string {
	if token := cr.request.Header.Get(concealHeader); token != "" {
		return token
	}
	return cr.request.URL.Query().Get(concealQuery)
}

func (cr *concealRequest) instance() (*concealInstance, string) {
	r, s := cr.request, cr.server
	token := cr.token()
	s.concealMu.Lock()
	e := s.concealInstances[token]
	s.concealMu.Unlock()
	owner, ok := concealOwner(r)
	if e == nil || !ok || e.owner != owner {
		return nil, token
	}
	authorization, valid := formCloseAuthorizationFingerprint(r.Context())
	formKind := "object"
	object := chiConcealObject(r, cr.native)
	if !cr.native {
		if kind := r.FormValue("_kind"); kind != "" {
			formKind = kind
		}
	}
	form := pickManagedFormCtx(cr.request.Context(), cr.entity, formKind)
	// Only the schema is immutable within this request and registry generation.
	// Re-evaluate authorization, object identity, grant expiry and generation.
	if form != cr.schemaForm {
		cr.schemaForm = form
		cr.schema = entityFormCloseSchema(cr.entity, form)
	}
	if !valid || e.authorization != authorization || e.generation != s.reg.Generation() || e.store != s.store || e.entity != cr.entity || e.form != form || e.object != object || e.schema != cr.schema || !s.concealNow().Before(e.expires) {
		s.removeConceal(token, owner)
		return nil, token
	}
	return e, token
}

func concealRouteID(r *http.Request) string { return strings.TrimSpace(chi.URLParam(r, "id")) }

func chiConcealObject(r *http.Request, native bool) string {
	if native {
		return concealRouteID(r)
	}
	return strings.TrimSpace(r.FormValue("_id"))
}

func (s *Server) issueConcealInstance(w http.ResponseWriter, r *http.Request, entity *metadata.Entity, form *metadata.FormModule, data map[string]any) {
	if len(concealedFormFields(form)) == 0 {
		return
	}
	blankConcealedValues(form, data["Values"])
	if _, err := metadata.FormConcealRules(entity, form); err != nil {
		return
	}
	owner, ok := concealOwner(r)
	if !ok && auth.UserFromContext(r.Context()) == nil {
		cookie := &http.Cookie{Name: "onebase_conceal_session", Value: uuid.NewString(), Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
		http.SetCookie(w, cookie)
		r = r.Clone(r.Context())
		r.AddCookie(cookie)
		owner, ok = concealOwner(r)
	}
	if !ok {
		return
	}
	if cr, _ := r.Context().Value(concealRequestKey{}).(*concealRequest); cr == nil {
		defer s.lockConceal(r.Context(), concealKey{owner: owner})()
	}
	authorization, valid := formCloseAuthorizationFingerprint(r.Context())
	if !valid {
		return
	}
	schema := entityFormCloseSchema(entity, form)
	generation := s.reg.Generation()
	previous := r.URL.Query().Get(concealQuery)
	now := s.concealNow()
	token := uuid.NewString()
	object := ""
	if isNew, _ := data["IsNew"].(bool); !isNew {
		object = fmt.Sprint(data["ID"])
	}
	s.concealMu.Lock()
	if s.concealInstances == nil {
		s.concealInstances = map[string]*concealInstance{}
	}
	// Reload of a rendered instance revokes it, while other tabs retain separate IDs.
	if previous != "" {
		if e := s.concealInstances[previous]; e != nil && e.owner == owner {
			delete(s.concealInstances, previous)
		}
	}
	count := 0
	for token, e := range s.concealInstances {
		if !now.Before(e.expires) {
			delete(s.concealInstances, token)
		} else if e.owner == owner {
			count++
		}
	}
	// Bounded admission fails closed. No eviction may revive an old instance.
	if count >= concealSessionLimit || len(s.concealInstances) >= concealServerLimit {
		s.concealMu.Unlock()
		return
	}
	s.concealInstances[token] = &concealInstance{owner: owner, authorization: authorization, generation: generation, store: s.store, entity: entity, form: form, schema: schema, object: object, expires: now.Add(concealInstanceTTL), grants: map[string]time.Time{}}
	s.concealMu.Unlock()
	data["ConcealContext"] = token
	target := *r.URL
	q := target.Query()
	q.Set(concealQuery, token)
	target.RawQuery = q.Encode()
	data["ConcealAction"] = target.RequestURI()
}

func concealedFormFields(form *metadata.FormModule) map[string]string {
	if form == nil {
		return nil
	}
	out := map[string]string{}
	form.Walk(func(el *metadata.FormElement) bool {
		if el != nil && el.Conceal {
			out[dpFieldName(el.DataPath)] = el.RevealWhen
		}
		return true
	})
	return out
}

func blankConcealedValues(form *metadata.FormModule, values any) {
	for name := range concealedFormFields(form) {
		switch m := values.(type) {
		case map[string]string:
			for k := range m {
				if strings.EqualFold(k, name) {
					m[k] = ""
				}
			}
		case map[string]any:
			for k := range m {
				if strings.EqualFold(k, name) {
					m[k] = ""
				}
			}
		}
	}
}

func (s *Server) concealedGrants(ctx context.Context, form *metadata.FormModule) map[string]bool {
	out := map[string]bool{}
	cr, _ := ctx.Value(concealRequestKey{}).(*concealRequest)
	if cr == nil || cr.server != s {
		return out
	}
	e, _ := cr.instance()
	if e == nil || e.form != form {
		return out
	}
	now := s.concealNow()
	for name, until := range e.grants {
		if now.Before(until) {
			out[strings.ToLower(name)] = true
		}
	}
	return out
}

func (s *Server) concealEventValues(ctx context.Context, form *metadata.FormModule, values map[string]any) []string {
	grants := s.concealedGrants(ctx, form)
	// A close replay is never a grant, nor a cache of disclosed values.
	if cr, _ := ctx.Value(concealRequestKey{}).(*concealRequest); cr != nil && cr.close != nil {
		grants = nil
	}
	var revealed []string
	for name := range concealedFormFields(form) {
		if grants[strings.ToLower(name)] {
			revealed = append(revealed, name)
			continue
		}
		for k := range values {
			if strings.EqualFold(k, name) {
				values[k] = ""
			}
		}
	}
	return revealed
}

func (s *Server) unrevealedConcealedFields(r *http.Request, entity *metadata.Entity, form *metadata.FormModule) map[string]bool {
	grants := s.concealedGrants(r.Context(), form)
	out := map[string]bool{}
	for name := range concealedFormFields(form) {
		if !grants[strings.ToLower(name)] {
			out[name] = true
		}
	}
	return out
}

// Reject input before defaults/hooks. Later trusted assignments are preserved.
func (s *Server) dropConcealedInput(r *http.Request, entity *metadata.Entity, form *metadata.FormModule, fields map[string]any) []string {
	var dropped []string
	for name := range s.unrevealedConcealedFields(r, entity, form) {
		for key := range fields {
			if strings.EqualFold(key, name) {
				delete(fields, key)
			}
		}
		dropped = append(dropped, name)
	}
	removeSubmittedFormFields(r, dropped)
	return dropped
}

func (s *Server) restoreConcealControllers(r *http.Request, entity *metadata.Entity, form *metadata.FormModule, obj *runtime.Object) {
	rules, err := metadata.FormConcealRules(entity, form)
	if err != nil {
		return
	}
	grants := s.concealedGrants(r.Context(), form)
	for _, rule := range rules {
		if rule.Controller != "" {
			obj.Set(rule.Controller, grants[strings.ToLower(rule.Field)] != rule.Negated)
		}
	}
}

// Only explicit assignments by a successful trusted event can issue or revoke.
// Ordinary reads/submits never refresh a grant's expiry.
func (s *Server) finishConcealEvent(r *http.Request, form *metadata.FormModule, entity *metadata.Entity, obj *runtime.Object, assigned map[string]struct{}, success bool) {
	cr, _ := r.Context().Value(concealRequestKey{}).(*concealRequest)
	if cr == nil {
		return
	}
	e, token := cr.instance()
	if e == nil {
		return
	}
	if obj.ID.String() != e.object && e.object != "" {
		s.removeConceal(token, e.owner)
		return
	}
	if e.object == "" && savedConcealObject(s, r, entity, obj) {
		s.removeConceal(token, e.owner)
		return
	}
	if !success {
		clear(e.grants)
		return
	}
	rules, err := metadata.FormConcealRules(entity, form)
	if err != nil {
		clear(e.grants)
		return
	}
	for _, rule := range rules {
		if rule.Controller == "" {
			continue
		}
		if _, ok := assigned[strings.ToLower(rule.Controller)]; !ok {
			continue
		}
		v, ok := obj.Get(rule.Controller).(bool)
		if access.FieldFormDiscloseAllowed(auth.UserFromContext(r.Context()), string(entity.Kind), entity.Name, rule.Field) &&
			!cr.audited[rule.Field] {
			delete(e.grants, rule.Field)
			continue
		}
		if ok && rule.Allows(v) {
			e.grants[rule.Field] = s.concealNow().Add(concealTTL)
			expires := s.concealNow().Add(concealInstanceTTL)
			s.concealMu.Lock()
			e.expires = expires
			s.concealMu.Unlock()
		} else {
			delete(e.grants, rule.Field)
		}
	}
}

func savedConcealObject(s *Server, r *http.Request, entity *metadata.Entity, obj *runtime.Object) bool {
	_, exists, err := s.store.EntityVersionExists(r.Context(), entity.Name, obj.ID)
	return err != nil || exists
}
