package ui

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/processor"
	"github.com/ivantit66/onebase/internal/widget"
)

const resultContextQuery = "_ob_result_context"

func processorResultCloseRoute(r *http.Request, name string) string {
	key := "processor|" + strings.ToLower(name)
	if token := r.URL.Query().Get(resultContextQuery); token != "" {
		key += "|result:" + token
	}
	return key
}

func (s *Server) releaseResultForm(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	s.resultFormMu.Lock()
	if c, ok := s.resultForms[token]; ok && c.owner == resultFormOwner(r) {
		delete(s.resultForms, token)
	}
	s.resultFormMu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

type resultFormRequest struct {
	processor            string
	parameter            string
	reference            interpreter.Ref
	keepSource           bool
	closeSourceOnDismiss bool
	closeBeforeShow      bool
	closeRelated         []interpreter.Ref
}

type resultFormContext struct {
	request resultFormRequest
	owner   string
	expires time.Time
}

type resultFormPayload struct {
	URL                  string   `json:"url"`
	Token                string   `json:"token"`
	KeepSource           bool     `json:"keepSource,omitempty"`
	CloseSourceOnDismiss bool     `json:"closeSourceOnDismiss,omitempty"`
	CloseBeforeShow      bool     `json:"closeBeforeShow,omitempty"`
	CloseRelated         []string `json:"closeRelated,omitempty"`
}

// An explicit result handoff consumes transient scalar display state. It does
// not relax the ordinary dirty contract, durable fields, service state or TPs.
func resultHandoffForm(entity *metadata.Entity, form *metadata.FormModule) *metadata.FormModule {
	if form == nil {
		return form
	}
	view := &metadata.FormModule{}
	for _, attr := range form.Attributes {
		if attr != nil && !attr.Save && !attr.MainAttribute && formAttrIsScalar(attr) &&
			entityField(entity, attr.Name) == nil && !entityServiceFieldName(attr.Name) {
			continue
		}
		view.Attributes = append(view.Attributes, attr)
	}
	return view
}

func resultFormOwner(r *http.Request) string {
	return formCloseAdmissionIdentity(r, formCloseIdentity(r))
}

// The builtin records intent. A handoff closes only a clean source. The optional
// keep-source mode opens the same authorized result without closing the card.
// It can close on dismissal, or wait for ordinary close checks on the source
// and explicitly named related documents before mounting the result.
func newResultFormBuiltin(sink **resultFormRequest, allowed bool) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if !allowed || len(args) < 3 || len(args) > 6 {
			return nil, fmt.Errorf("ОткрытьФормуРезультата(Обработка, Ссылка, Параметр [, ОставитьКарточку [, ЗакрытьКарточкуПослеРезультата [, ЗакрытьПередПоказом]]]) доступна только в команде карточки")
		}
		var keepSource, closeSourceOnDismiss bool
		if len(args) >= 4 {
			var ok bool
			if keepSource, ok = args[3].(bool); !ok {
				return nil, fmt.Errorf("ОткрытьФормуРезультата: ОставитьКарточку должно быть булевым значением")
			}
		}
		if len(args) >= 5 {
			var ok bool
			if closeSourceOnDismiss, ok = args[4].(bool); !ok || (closeSourceOnDismiss && !keepSource) {
				return nil, fmt.Errorf("ОткрытьФормуРезультата: ЗакрытьКарточкуПослеРезультата требует булева значения и сохранённой открытой карточки")
			}
		}
		name, nameOK := args[0].(string)
		ref, refOK := args[1].(*interpreter.Ref)
		parameter, paramOK := args[2].(string)
		if !nameOK || !paramOK || !refOK || ref == nil || strings.TrimSpace(name) == "" || strings.TrimSpace(parameter) == "" {
			return nil, fmt.Errorf("ОткрытьФормуРезультата: нужны имя обработки, типизированная ссылка и имя параметра")
		}
		if _, err := uuid.Parse(ref.UUID); err != nil {
			return nil, fmt.Errorf("ОткрытьФормуРезультата: запись должна быть сохранена")
		}
		request := &resultFormRequest{processor: name, parameter: parameter, reference: *ref, keepSource: keepSource, closeSourceOnDismiss: closeSourceOnDismiss}
		if len(args) == 6 {
			items, ok := args[5].(*interpreter.Array)
			if !ok || items == nil || !keepSource || closeSourceOnDismiss || len(items.Iterate()) > 8 {
				return nil, fmt.Errorf("ОткрытьФормуРезультата: ЗакрытьПередПоказом требует массив ссылок на документы и режим сохранённой карточки")
			}
			request.closeBeforeShow = true
			for _, value := range items.Iterate() {
				related, ok := value.(*interpreter.Ref)
				if !ok || related == nil || related.Kind != metadata.KindDocument || strings.TrimSpace(related.Type) == "" {
					return nil, fmt.Errorf("ОткрытьФормуРезультата: нужны типизированные ссылки на документы для закрытия")
				}
				if id, err := uuid.Parse(related.UUID); err != nil || id == uuid.Nil {
					return nil, fmt.Errorf("ОткрытьФормуРезультата: связанный документ должен быть записан")
				}
				request.closeRelated = append(request.closeRelated, *related)
			}
		}
		*sink = request
		return nil, nil
	}
}

// adoptPersistedFormBuiltin is for a signed idle handler observing a completed
// background write. Adopting a version cannot replace unsaved fields or table
// parts. The existing result handoff checks the same state again before closing.
func (s *Server) adoptPersistedFormBuiltin(source *formObjectThis) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 0 || source.isNew || source.saved {
			return false, nil
		}
		ctx := source.liveCtx()
		record, err := s.recordForRequest(ctx, source.entity, source.obj.ID)
		if err != nil {
			return false, nil
		}
		readable, err := s.rowAllowedContextResult(ctx, source.entity, "read", record)
		version := persistedEntityVersion(record)
		if err != nil || !readable || version < 1 {
			return false, nil
		}
		view := resultHandoffForm(source.entity, source.form)
		if s.managedCloseStateDirtyReason(ctx, source.entity, view, source.obj,
			snapshotFieldValues(source.obj.Fields), source.obj.TablePartRows, nil) != "" {
			return false, nil
		}
		// A clean application can advance from its signed business state to a
		// receipt-only revision and must emit a proof for that revision.
		var merge *callFormMerge
		var digest string
		if hasBidReceipt(source.entity) {
			merge, _ = ctx.Value(operatorCallFormKey{}).(*callFormMerge)
			if merge != nil {
				var ok bool
				digest, ok = s.storedCallDigest(ctx, source.entity, source.obj.ID, record)
				if !ok || source.expectedVersion == nil || !merge.accepts(*source.expectedVersion, digest) {
					return false, nil
				}
			}
		}
		// Never publish a later revision that was not part of the comparison.
		current, err := s.recordForRequest(ctx, source.entity, source.obj.ID)
		if err != nil || persistedEntityVersion(current) != version {
			return false, nil
		}
		source.expectedVersion = &version
		source.obj.Fields["_version"] = version
		if merge != nil {
			merge.savedDigest, merge.savedVersion = digest, version
		}
		source.adopted = true
		return true, nil
	}
}

func (s *Server) resultFormAllowed(r *http.Request, request resultFormRequest) (*processor.Processor, error) {
	proc := s.reg.GetProcessor(request.processor)
	entity := s.reg.GetEntity(request.reference.Type)
	if proc == nil || pickProcessorManagedFormCtx(r.Context(), proc) == nil || entity == nil || entity.Kind != request.reference.Kind ||
		!s.can(r, "processor", proc.Name, "run") || !s.canRunExternalProc(r, proc) {
		return nil, fmt.Errorf("форма результата недоступна")
	}
	validParam := false
	for _, p := range proc.Params {
		if p.Name == request.parameter && strings.EqualFold(p.Type, "reference:"+entity.Name) {
			validParam = true
		}
	}
	checker := widget.New(s.reg, s.store)
	checker.User = auth.UserFromContext(r.Context())
	if !validParam || !checker.ReferenceAllowed(r.Context(), entity.Name, request.reference.UUID) {
		return nil, fmt.Errorf("форма результата недоступна")
	}
	return proc, nil
}

func (s *Server) prepareResultForm(r *http.Request, request *resultFormRequest, source *formObjectThis, dirty bool, dirtyReason string) (*resultFormPayload, error) {
	if request == nil {
		return nil, nil
	}
	if source == nil || source.obj == nil || source.entity == nil ||
		source.obj.ID.String() != request.reference.UUID || !strings.EqualFold(source.entity.Name, request.reference.Type) {
		logResultFormRefusal(r, request, source, dirty, dirtyReason)
		return nil, fmt.Errorf("ОткрытьФормуРезультата: нужна сохранённая ссылка исходной карточки")
	}
	if request.keepSource {
		if source.isNew && !source.saved {
			return nil, fmt.Errorf("ОткрытьФормуРезультата: исходная карточка ещё не записана")
		}
	} else if (!source.saved && !source.adopted) || dirty {
		logResultFormRefusal(r, request, source, dirty, dirtyReason)
		return nil, fmt.Errorf("ОткрытьФормуРезультата: исходная карточка должна быть успешно записана без несохранённых изменений")
	}
	proc, err := s.resultFormAllowed(r, *request)
	if err != nil {
		return nil, err
	}
	closeRelated := make([]string, 0, len(request.closeRelated))
	for _, ref := range request.closeRelated {
		entity := s.reg.GetEntity(ref.Type)
		if entity == nil || entity.Kind != metadata.KindDocument {
			return nil, fmt.Errorf("ОткрытьФормуРезультата: связанный документ недоступен")
		}
		if strings.EqualFold(entity.Name, request.reference.Type) && strings.EqualFold(ref.UUID, request.reference.UUID) {
			continue
		}
		if s.can(r, string(metadata.KindDocument), entity.Name, "read") {
			closeRelated = append(closeRelated, "/ui/document/"+url.PathEscape(entity.Name)+"/"+ref.UUID)
		}
	}
	now := time.Now()
	owner := resultFormOwner(r)
	token := uuid.NewString()
	s.resultFormMu.Lock()
	defer s.resultFormMu.Unlock()
	if s.resultForms == nil {
		s.resultForms = make(map[string]resultFormContext)
	}
	owned := 0
	for key, c := range s.resultForms {
		if now.After(c.expires) {
			delete(s.resultForms, key)
		} else if c.owner == owner {
			owned++
		}
	}
	if owned >= 32 || len(s.resultForms) >= 2048 {
		return nil, fmt.Errorf("слишком много открытых контекстов результата")
	}
	s.resultForms[token] = resultFormContext{request: *request, owner: owner, expires: now.Add(8 * time.Hour)}
	return &resultFormPayload{
		Token: token, URL: "/ui/processor/" + url.PathEscape(proc.Name) + "?" + resultContextQuery + "=" + token,
		KeepSource:           request.keepSource,
		CloseSourceOnDismiss: request.closeSourceOnDismiss,
		CloseBeforeShow:      request.closeBeforeShow,
		CloseRelated:         closeRelated,
	}, nil
}

// logResultFormRefusal — диагностика отказа ОткрытьФормуРезультата в журнал
// сервера (не оператору): первая причина — карточка не записана в этом
// обработчике, ссылка не та или имя поля/ТЧ/реквизита формы, расходящегося
// с базой. Значений нет — только длина и отпечаток. Поведение не меняет.
func logResultFormRefusal(r *http.Request, request *resultFormRequest, source *formObjectThis, dirty bool, dirtyReason string) {
	var reasons []string
	attrs := []any{"processor", request.processor, "reference_type", request.reference.Type, "reference", request.reference.UUID, "user", currentUserLogin(r)}
	switch {
	case source == nil || source.obj == nil:
		reasons = append(reasons, "no-source-object")
	default:
		if !source.saved {
			reasons = append(reasons, "saved=false: Объект.Записать() в этом обработчике не выполнен или откатился")
		}
		if id := source.obj.ID.String(); id != request.reference.UUID {
			reasons = append(reasons, "id-mismatch: source="+id)
		}
		if source.entity == nil || !strings.EqualFold(source.entity.Name, request.reference.Type) {
			name := ""
			if source.entity != nil {
				name = source.entity.Name
			}
			reasons = append(reasons, "entity-mismatch: source="+name)
		}
	}
	if dirty {
		if dirtyReason == "" {
			dirtyReason = "dirty без причины"
		}
		reasons = append(reasons, "dirty: "+dirtyReason)
	}
	attrs = append(attrs, "reason", strings.Join(reasons, "; "))
	slog.Warn("ОткрытьФормуРезультата: отказ гарда исходной карточки", attrs...)
}

// The opaque context is rechecked on GET, every command, and close-intent.
// Its record identity is never taken from editable browser fields.
func (s *Server) readResultForm(r *http.Request, processorName string) (*resultFormContext, error) {
	token := r.URL.Query().Get(resultContextQuery)
	if token == "" {
		return nil, nil
	}
	s.resultFormMu.Lock()
	c, exists := s.resultForms[token]
	s.resultFormMu.Unlock()
	if !exists || c.owner != resultFormOwner(r) || time.Now().After(c.expires) || !strings.EqualFold(c.request.processor, processorName) {
		return nil, fmt.Errorf("контекст результата недоступен или истёк")
	}
	if _, err := s.resultFormAllowed(r, c.request); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Server) applyResultFormParameter(r *http.Request, processorName string, values map[string]any) error {
	c, err := s.readResultForm(r, processorName)
	if err != nil || c == nil {
		return err
	}
	// The posted identity may be absent (unplaced/read-only), but must not
	// replace the server binding even if a hand-written request submits it.
	for name, value := range values {
		if strings.EqualFold(name, c.request.parameter) {
			if fmt.Sprint(value) != c.request.reference.UUID && value != nil {
				return fmt.Errorf("параметр ссылки формы результата неизменяем")
			}
			delete(values, name)
		}
	}
	values[c.request.parameter] = c.request.reference.UUID
	return nil
}

func (s *Server) resultCloseBuiltin(r *http.Request, processorName string, sink *bool, allowed bool) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		c, err := s.readResultForm(r, processorName)
		if err != nil || c == nil || !allowed || len(args) != 0 {
			return nil, fmt.Errorf("ЗакрытьФормуРезультата доступна только в команде текущей формы результата")
		}
		*sink = true
		return nil, nil
	}
}
