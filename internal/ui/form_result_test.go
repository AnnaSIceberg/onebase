package ui

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/processor"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func resultTestServer(t *testing.T) (*Server, *metadata.Entity, *processor.Processor) {
	t.Helper()
	s, e, _ := setupDeleteActionServer(t)
	f := e.Forms[0]
	f.Elements = append(f.Elements, &metadata.FormElement{Kind: metadata.FormElementButton, Name: "Завершить", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Завершить"}})
	f.ProgramAST = mustParse(t, `
Процедура Завершить()
  Объект.Записать();
  ОткрытьФормуРезультата("Результат", Объект.Ссылка, "Документ");
КонецПроцедуры
`)
	mini := processorExecutionForm(
		&metadata.FormElement{Kind: metadata.FormElementButton, Name: "Доп", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Доп"}},
		&metadata.FormElement{Kind: metadata.FormElementButton, Name: "Номер", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Номер"}},
	)
	mini.ProgramAST = mustParse(t, `
Процедура Доп()
  ОткрытьФорму(Параметры.Документ);
  ЗакрытьФормуРезультата();
КонецПроцедуры
Процедура Номер()
  Сообщить(Параметры.Документ.Наименование);
КонецПроцедуры
`)
	proc := &processor.Processor{Name: "Результат", Params: []processor.Param{{Name: "Документ", Type: "reference:" + e.Name}}, Forms: []*metadata.FormModule{mini}}
	s.reg.LoadProcessors([]*processor.Processor{proc})
	return s, e, proc
}

func resultSourceEvent(t *testing.T, s *Server, e *metadata.Entity, values url.Values, users ...*auth.User) formEventResponse {
	t.Helper()
	req := httptest.NewRequest("POST", "/ui/catalog/"+e.Name+"/form-event", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rc := chi.NewRouteContext()
	rc.URLParams.Add("kind", "catalog")
	rc.URLParams.Add("entity", e.Name)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
	if len(users) > 0 {
		req = req.WithContext(auth.ContextWithUser(req.Context(), users[0]))
	}
	rec := httptest.NewRecorder()
	s.handleManagedFormEvent(rec, req)
	return decodeFormEventResponse(t, rec.Body.Bytes())
}

func resultProcessorEvent(t *testing.T, s *Server, proc *processor.Processor, payload *resultFormPayload, element string, extra url.Values, users ...*auth.User) formEventResponse {
	t.Helper()
	if extra == nil {
		extra = url.Values{}
	}
	extra.Set("_element", element)
	extra.Set("_event", "Нажатие")
	req := httptest.NewRequest("POST", "/ui/processor/"+proc.Name+"/form-event?"+resultContextQuery+"="+payload.Token, strings.NewReader(extra.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rc := chi.NewRouteContext()
	rc.URLParams.Add("name", proc.Name)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
	if len(users) > 0 {
		req = req.WithContext(auth.ContextWithUser(req.Context(), users[0]))
	}
	rec := httptest.NewRecorder()
	s.handleProcessorFormEvent(rec, req)
	return decodeFormEventResponse(t, rec.Body.Bytes())
}

func TestResultFormAuthorizationRecheckedOnCommands(t *testing.T) {
	s, e, proc := resultTestServer(t)
	permissions := auth.Permission{
		Catalogs:   map[string][]string{e.Name: {"read", "write"}},
		Processors: map[string][]string{proc.Name: {"run"}},
		RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
			e.Name: {"read": {Field: "Наименование", Op: "eq", Value: auth.RowValue{User: "login"}}},
		}},
	}
	owner := &auth.User{ID: "owner-id", Login: "owner", Roles: []*auth.Role{{Name: "ReaderWriter", Permissions: permissions}}}
	saved := resultSourceEvent(t, s, e, url.Values{"_event": {"Нажатие"}, "_element": {"Завершить"}, "Наименование": {"owner"}}, owner)
	if !saved.OK || saved.ResultForm == nil {
		t.Fatalf("authorized result failed: %+v", saved)
	}
	if got := resultProcessorEvent(t, s, proc, saved.ResultForm, "Номер", nil, owner); !got.OK {
		t.Fatalf("owner's independent command failed: %+v", got)
	}
	foreign := &auth.User{ID: "other-id", Login: "other", IsAdmin: true}
	if got := resultProcessorEvent(t, s, proc, saved.ResultForm, "Номер", nil, foreign); got.OK || len(got.Messages) != 0 {
		t.Fatalf("foreign context disclosed record: %+v", got)
	}
	// Same principal keeps the context identity, but now fails its row policy.
	changed := *owner
	changed.Login = "different-owner"
	if got := resultProcessorEvent(t, s, proc, saved.ResultForm, "Номер", nil, &changed); got.OK || len(got.Messages) != 0 {
		t.Fatalf("RLS changed but result still ran: %+v", got)
	}
	revoked := *owner
	revoked.Roles = []*auth.Role{{Permissions: auth.Permission{Processors: map[string][]string{proc.Name: {"run"}}}}}
	if got := resultProcessorEvent(t, s, proc, saved.ResultForm, "Номер", nil, &revoked); got.OK || len(got.Messages) != 0 {
		t.Fatalf("revoked read permission still disclosed result: %+v", got)
	}
}

func TestResultFormSavedIdentityAndOwnCommands(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "existing"}[existing], func(t *testing.T) {
			s, e, proc := resultTestServer(t)
			values := url.Values{"_event": {"Нажатие"}, "_element": {"Завершить"}, "Наименование": {"RESULT-42"}}
			if existing {
				id := uuid.New()
				if err := s.store.Upsert(context.Background(), e.Name, id, map[string]any{"Наименование": "old"}, e); err != nil {
					t.Fatal(err)
				}
				values.Set("_id", id.String())
			}
			resp := resultSourceEvent(t, s, e, values)
			if !resp.OK || resp.ResultForm == nil || resp.Dirty == nil || *resp.Dirty {
				t.Fatalf("no committed result: %+v", resp)
			}
			mini := resultProcessorEvent(t, s, proc, resp.ResultForm, "Номер", url.Values{"Документ": {uuid.NewString()}})
			if !mini.OK || strings.Join(mini.Messages, "") != "RESULT-42" {
				t.Fatalf("result binding was lost/replaced: %+v", mini)
			}
			action := resultProcessorEvent(t, s, proc, resp.ResultForm, "Доп", nil)
			if !action.OK || !action.CloseResultForm || action.Navigation == nil {
				t.Fatalf("missing instance-local navigation + close: %+v", action)
			}
			// Each completion has an independent opaque identity even for one proc.
			second := resultSourceEvent(t, s, e, url.Values{"_event": {"Нажатие"}, "_element": {"Завершить"}, "Наименование": {"OTHER-99"}})
			if !second.OK || second.ResultForm.Token == resp.ResultForm.Token {
				t.Fatal("result instances share their identity")
			}
		})
	}
}

func TestResultFormCanKeepDirtySourceOpen(t *testing.T) {
	s, ent, proc := resultTestServer(t)
	ent.Forms[0].ProgramAST = mustParse(t, `
Процедура Завершить()
  ОткрытьФормуРезультата("Результат", Объект.Ссылка, "Документ", Истина);
КонецПроцедуры
`)
	id := uuid.New()
	if err := s.store.Upsert(context.Background(), ent.Name, id, map[string]any{"Наименование": "saved name"}, ent); err != nil {
		t.Fatal(err)
	}
	resp := resultSourceEvent(t, s, ent, url.Values{
		"_event": {"Нажатие"}, "_element": {"Завершить"}, "_id": {id.String()},
		"Наименование": {"unsaved edit"},
	})
	if !resp.OK || resp.ResultForm == nil || !resp.ResultForm.KeepSource || resp.Dirty == nil || !*resp.Dirty {
		t.Fatalf("no retained result for dirty source: %+v", resp)
	}
	if resp.ResultForm.CloseSourceOnDismiss {
		t.Fatal("existing keep-source callers must not close their card")
	}
	mini := resultProcessorEvent(t, s, proc, resp.ResultForm, "Номер", nil)
	if !mini.OK || strings.Join(mini.Messages, "") != "saved name" {
		t.Fatalf("result did not read the saved record: %+v", mini)
	}
	newCard := resultSourceEvent(t, s, ent, url.Values{
		"_event": {"Нажатие"}, "_element": {"Завершить"}, "Наименование": {"not persisted"},
	})
	if newCard.OK || newCard.ResultForm != nil {
		t.Fatalf("unsaved card received a result context: %+v", newCard)
	}
}

func TestResultFormCanCloseSourceOnDismiss(t *testing.T) {
	s, ent, _ := resultTestServer(t)
	ent.Forms[0].ProgramAST = mustParse(t, `
Процедура Завершить()
  ОткрытьФормуРезультата("Результат", Объект.Ссылка, "Документ", Истина, Истина);
КонецПроцедуры
`)
	id := uuid.New()
	if err := s.store.Upsert(context.Background(), ent.Name, id, map[string]any{"Наименование": "saved name"}, ent); err != nil {
		t.Fatal(err)
	}
	resp := resultSourceEvent(t, s, ent, url.Values{
		"_event": {"Нажатие"}, "_element": {"Завершить"}, "_id": {id.String()},
		"Наименование": {"unsaved edit"},
	})
	if !resp.OK || resp.ResultForm == nil || !resp.ResultForm.KeepSource ||
		!resp.ResultForm.CloseSourceOnDismiss || resp.Dirty == nil || !*resp.Dirty {
		t.Fatalf("the result lost its request to check closing the source: %+v", resp)
	}
}

func TestResultFormFailureDoesNotPublish(t *testing.T) {
	for _, tail := range []string{`ВызватьИсключение "failed";`, `Объект.Наименование = "not saved";`} {
		s, e, _ := resultTestServer(t)
		e.Forms[0].ProgramAST = mustParse(t, `
Процедура Завершить()
 Объект.Записать();
 ОткрытьФормуРезультата("Результат", Объект.Ссылка, "Документ");
 `+tail+`
КонецПроцедуры`)
		resp := resultSourceEvent(t, s, e, url.Values{"_event": {"Нажатие"}, "_element": {"Завершить"}, "Наименование": {"saved"}})
		if resp.OK || resp.ResultForm != nil {
			t.Fatalf("failed/dirty completion published a result: %+v", resp)
		}
	}
}

func TestResultFormConsumesOnlyTransientDisplayAfterSave(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, scenario := range []string{"handoff", "ordinary", "entity-mutation"} {
			t.Run(map[bool]string{false: "new", true: "existing"}[existing]+"/"+scenario, func(t *testing.T) {
				s, e, _ := resultTestServer(t)
				f := e.Forms[0]
				f.Attributes = append(f.Attributes, &metadata.FormAttribute{Name: "DisplayText", TypeRef: "string", Save: false})
				tail := ""
				if scenario == "entity-mutation" {
					tail += "Объект.Наименование = \"not saved\";\n"
				}
				if scenario != "ordinary" {
					tail += "ОткрытьФормуРезультата(\"Результат\", Объект.Ссылка, \"Документ\");"
				}
				f.ProgramAST = mustParse(t, `
Процедура Завершить()
  Объект.Записать();
  Объект.DisplayText = "computed after the durable save";
  `+tail+`
КонецПроцедуры`)
				values := url.Values{"_event": {"Нажатие"}, "_element": {"Завершить"}, "Наименование": {"saved"}}
				if existing {
					id := uuid.New()
					if err := s.store.Upsert(context.Background(), e.Name, id, map[string]any{"Наименование": "before"}, e); err != nil {
						t.Fatal(err)
					}
					values.Set("_id", id.String())
				}
				resp := resultSourceEvent(t, s, e, values)
				switch scenario {
				case "handoff":
					if !resp.OK || resp.ResultForm == nil || resp.Dirty == nil || *resp.Dirty {
						t.Fatalf("explicit handoff rejected consumed display state: %+v", resp)
					}
				case "ordinary":
					if !resp.OK || resp.ResultForm != nil || resp.Dirty == nil || *resp.Dirty ||
						resp.Values["DisplayText"] != "computed after the durable save" {
						t.Fatalf("nonpersistent display state should be returned without marking the saved form dirty: %+v", resp)
					}
				case "entity-mutation":
					if resp.OK || resp.ResultForm != nil || resp.Dirty == nil || !*resp.Dirty {
						t.Fatalf("unsaved entity state passed the handoff: %+v", resp)
					}
				}
			})
		}
	}
}

func TestFormIdleAdoptsOnlyMatchingPersistedResult(t *testing.T) {
	s, ent, _ := resultTestServer(t)
	form := ent.Forms[0]
	form.Handlers = map[metadata.FormEventType]string{metadata.FormEventOnOpen: "ПриОткрытии"}
	form.ProgramAST = mustParse(t, `
Процедура ПриОткрытии()
    ПодключитьОбработчикОжидания("Квитанция", 2);
КонецПроцедуры
Процедура Квитанция()
    Если ПодтвердитьЗаписанноеСостояниеФормы() Тогда
        ОткрытьФормуРезультата("Результат", Объект.Ссылка, "Документ");
    КонецЕсли;
КонецПроцедуры
`)
	actor := &auth.User{ID: "receipt-actor", Login: "operator", IsAdmin: true}
	id := uuid.New()
	ctx := context.Background()
	if err := s.store.Upsert(ctx, ent.Name, id, map[string]any{"Наименование": "до ответа"}, ent); err != nil {
		t.Fatal(err)
	}
	open := idleFormEvent(t, s, ent, actor, url.Values{
		"_id": {id.String()}, "_event": {"ПриОткрытии"},
	})
	if !open.OK || len(open.Idle) != 1 {
		t.Fatalf("signed handler was not attached: %+v", open)
	}
	if err := s.store.Upsert(ctx, ent.Name, id, map[string]any{"Наименование": "квитанция"}, ent); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"несохранённая правка", false},
		{"квитанция", true},
	} {
		poll := idleTick(open.Idle[0].Proc, open.Idle[0].Token, tc.name)
		poll.Set("_id", id.String())
		poll.Set("_version", "1")
		resp := idleFormEvent(t, s, ent, actor, poll)
		if !resp.OK || (resp.ResultForm != nil) != tc.want || (resp.Version == 2) != tc.want {
			t.Fatalf("unexpected adoption for %q: %+v", tc.name, resp)
		}
	}
	record, err := s.recordForRequest(ctx, ent, id)
	if err != nil || persistedEntityVersion(record) != 2 || record["Наименование"] != "квитанция" {
		t.Fatalf("observing the receipt changed the record: %v, %v", record, err)
	}
}

func TestFormIdleReceiptAfterRequestRead(t *testing.T) {
	s, ent, _ := resultTestServer(t)
	id := uuid.New()
	base := auth.ContextWithUser(context.Background(), &auth.User{ID: "operator", IsAdmin: true})
	ctx, writes := storage.WithWriteCounter(base)
	ctx = withRequestRecordCache(ctx, writes)
	save := func(name string) {
		if err := s.store.Upsert(base, ent.Name, id, map[string]any{"Наименование": name}, ent); err != nil {
			t.Fatal(err)
		}
	}
	save("pending")
	if _, err := s.recordForRequest(ctx, ent, id); err != nil {
		t.Fatal(err)
	}
	save("receipt")
	for _, name := range []string{"pending", "edited", "receipt"} {
		src := &formObjectThis{ctx: ctx, srv: s, entity: ent, form: ent.Forms[0], obj: &runtime.Object{ID: id, Fields: map[string]any{"Наименование": name}}}
		ok, err := s.adoptPersistedFormBuiltin(src)(nil, "", 0)
		if err != nil || ok != (name == "receipt") || src.adopted != (name == "receipt") {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
	}
}
