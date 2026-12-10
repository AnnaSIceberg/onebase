package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestKPIHistoryExistingRowFromManagedFormMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		button := func(name string) *metadata.FormElement {
			return &metadata.FormElement{Kind: metadata.FormElementButton, Name: name,
				Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: name}}
		}
		form := managedObjectForm(button("OpenHistory"), button("SaveHistory"))
		form.Name, form.EntityName, form.InstanceContext = kpiHistoryForm, kpiHistoryCatalog, true
		for _, name := range []string{"Ticket", "Parameter", "MinBound", "MaxBound"} {
			form.Attributes = append(form.Attributes, &metadata.FormAttribute{Name: name, TypeRef: "string"})
		}
		form.ProgramAST = mustParse(t, `
Процедура OpenHistory()
	Результат = ОткрытьСтрокуИсторииKPI("2026-07-28T07:08:09Z", Объект.Parameter, "A");
	Объект.Ticket = Результат.Ожидание;
	Объект.MinBound = Результат.Минимум;
	Объект.MaxBound = Результат.Максимум;
КонецПроцедуры
Процедура SaveHistory()
	СохранитьСтрокуИсторииKPI(Объект.Ticket, Объект.MinBound, Объект.MaxBound);
КонецПроцедуры
`)
		directionField := metadata.Field{Name: "Направление", Type: "reference:" + kpiHistoryCatalog, RefEntity: kpiHistoryCatalog}
		cards := &metadata.Entity{Name: "Пользователи", Kind: metadata.KindCatalog,
			Fields:     []metadata.Field{{Name: "УчётнаяЗапись", Type: "reference:_users", RefEntity: "_users"}},
			TableParts: []metadata.TablePart{{Name: "СписокНаправлений", Fields: []metadata.Field{directionField}}}}
		directions := &metadata.Entity{Name: kpiHistoryCatalog, Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Наименование", Type: metadata.FieldTypeString},
				{Name: kpiHistoryEnabled, Type: metadata.FieldTypeBool}}, Forms: []*metadata.FormModule{form}}
		ir := &metadata.InfoRegister{Name: kpiHistoryRegister, Periodic: true,
			Dimensions: []metadata.Field{directionField, {Name: "Параметр", Type: metadata.FieldTypeString},
				{Name: "КатегорияМастераKPI", Type: metadata.FieldTypeString}},
			Resources: []metadata.Field{{Name: kpiHistoryMin, Type: metadata.FieldTypeNumber},
				{Name: kpiHistoryMax, Type: metadata.FieldTypeNumber}}}
		repo := auth.NewRepo(db)
		if err := repo.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		srv := newSubmitTestServerOn(t, db, []*metadata.Entity{directions, cards})
		srv.reg.Load(runtime.LoadOptions{Entities: []*metadata.Entity{directions, cards}, InfoRegs: []*metadata.InfoRegister{ir}})
		for _, err := range []error{db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{ir}), db.EnsureAuditSchema(ctx)} {
			if err != nil {
				t.Fatal(err)
			}
		}

		own, other := uuid.New(), uuid.New()
		setDirection := func(id uuid.UUID, enabled bool) {
			t.Helper()
			if err := db.Upsert(ctx, directions.Name, id, map[string]any{"Наименование": "Test", kpiHistoryEnabled: enabled}, directions); err != nil {
				t.Fatal(err)
			}
		}
		setDirection(own, true)
		setDirection(other, true)
		period, _ := time.Parse(time.RFC3339, "2026-07-28T07:08:09Z")
		makeKey := func(id uuid.UUID, parameter string) storage.InfoRegEditKey {
			return storage.InfoRegEditKey{Period: &period, Dimensions: map[string]any{
				"Направление": id.String(), "Параметр": parameter, "КатегорияМастераKPI": "A"}}
		}
		for _, key := range []storage.InfoRegEditKey{makeKey(own, "P"), makeKey(own, "Other"), makeKey(other, "P")} {
			if err := db.InfoRegSet(ctx, ir, key.Dimensions, map[string]any{kpiHistoryMin: "1.25", kpiHistoryMax: "4"}, key.Period); err != nil {
				t.Fatal(err)
			}
		}
		user := func(role string, ops ...string) *auth.User {
			t.Helper()
			card := uuid.New()
			actor, err := repo.Create(ctx, "qa-"+card.String(), "test-kpi-password", "Test", false)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Upsert(ctx, cards.Name, card, map[string]any{"УчётнаяЗапись": actor.ID}, cards); err != nil {
				t.Fatal(err)
			}
			part := cards.TableParts[0]
			if err := db.UpsertTablePartRows(ctx, cards.Name, part.Name, card,
				[]map[string]any{{"Направление": own.String()}}, part); err != nil {
				t.Fatal(err)
			}
			actor.Roles = []*auth.Role{{
				Name: role, Permissions: auth.Permission{Catalogs: map[string][]string{kpiHistoryCatalog: {"read"}},
					InfoRegs: map[string][]string{kpiHistoryRegister: ops}},
			}}
			return actor
		}
		finance := user("ФинансовыйРуководитель", "read", "update")
		for _, op := range []string{"write", "create", "delete"} {
			if finance.Has("inforeg", ir.Name, op) {
				t.Fatalf("update granted %s", op)
			}
		}

		router := chi.NewRouter()
		srv.Mount(router)
		path := "/ui/catalog/" + kpiHistoryCatalog
		request := func(actor *auth.User, session, verb, suffix string, body url.Values) *http.Request {
			r := httptest.NewRequest(verb, path+suffix, strings.NewReader(body.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.AddCookie(&http.Cookie{Name: "onebase_session", Value: session})
			return r.WithContext(auth.ContextWithUser(r.Context(), actor))
		}
		openInstance := func(actor *auth.User, session string, id uuid.UUID) string {
			t.Helper()
			r := request(actor, session, http.MethodGet, "/"+id.String(), nil)
			data := map[string]any{"Form": form, "FormCloseSchema": entityFormCloseSchema(directions, form), "ID": id}
			srv.issueManagedFormInstance(r, data)
			if token, ok := data["FormInstance"].(string); ok && token != "" {
				return token
			}
			t.Fatal("form did not issue a signed context")
			return ""
		}
		event := func(actor *auth.User, session string, id uuid.UUID, instance, command string, values url.Values) formEventResponse {
			t.Helper()
			if values == nil {
				values = url.Values{}
			}
			values.Set("_kind", "object")
			values.Set("_id", id.String())
			values.Set("_version", "1")
			values.Set("_element", command)
			values.Set("_event", string(metadata.FormEventOnClick))
			r := request(actor, session, http.MethodPost, "/form-event", values)
			if instance != "" {
				r.Header.Set(managedFormInstanceHeader, instance)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, r)
			return decodeFormEventResponse(t, rec.Body.Bytes())
		}
		open := func(actor *auth.User, session string, id uuid.UUID, instance, parameter string) formEventResponse {
			return event(actor, session, id, instance, "OpenHistory", url.Values{"Parameter": {parameter}})
		}
		save := func(session string, id uuid.UUID, instance, expectation, min, max string) formEventResponse {
			return event(finance, session, id, instance, "SaveHistory", url.Values{
				"Ticket": {expectation}, "MinBound": {min}, "MaxBound": {max}, kpiHistoryEnabled: {"true"},
			})
		}
		expectError := func(resp formEventResponse, fragment string) {
			t.Helper()
			if resp.OK || !strings.Contains(resp.Error, fragment) {
				t.Fatalf("expected %q, got ok=%v: %s", fragment, resp.OK, resp.Error)
			}
		}
		record := func(key storage.InfoRegEditKey) *storage.InfoRegEditRecord {
			t.Helper()
			row, err := db.InfoRegReadForEdit(ctx, ir, key, nil)
			if err != nil || row == nil {
				t.Fatalf("read fixture row: %v", err)
			}
			return row
		}

		first := openInstance(finance, "first", own)
		second := openInstance(finance, "first", own)
		opened := open(finance, "first", own, first, "P")
		token := anyString(opened.Values["Ticket"])
		if !opened.OK || token == "" || opened.Values["MinBound"] != "1.25" {
			t.Fatalf("open own KPI row via form-event: ok=%v error=%s", opened.OK, opened.Error)
		}
		expectError(open(finance, "first", own, first, "Missing"), "Настройка KPI недоступна")
		expectError(open(finance, "first", other, openInstance(finance, "first", other), "P"), "Настройка KPI недоступна")
		expectError(open(finance, "first", own, "", "P"), "Настройка KPI недоступна")
		for _, role := range []string{"Кассир", "СтаршийКассир", "ФинансовыйРуководитель"} {
			actor := user(role, "read")
			expectError(open(actor, "cash", own, openInstance(actor, "cash", own), "P"), "Настройка KPI недоступна")
		}

		original := record(makeKey(own, "P"))
		expectError(save("first", own, second, token, "2", "5"), "Настройка KPI недоступна")
		expectError(save("other", own, openInstance(finance, "other", own), token, "2", "5"), "Настройка KPI недоступна")
		expectError(save("first", other, openInstance(finance, "first", other), token, "2", "5"), "Настройка KPI недоступна")
		expectError(save("first", own, first, token, "6", "5"), "числовые границы")
		expectError(save("first", own, first, token, "1e10", "50"), "числовые границы")

		setDirection(own, false)
		expectError(save("first", own, first, token, "2", "5"), "Настройка KPI недоступна")
		expectError(open(finance, "first", own, first, "P"), "Настройка KPI недоступна")
		setDirection(own, true)

		// Compromise neither business data nor the revision if the audit write fails.
		if _, err := db.Exec(ctx, "DROP TABLE _audit"); err != nil {
			t.Fatal(err)
		}
		expectError(save("first", own, first, token, "2", "5"), "Не удалось обработать настройку KPI")
		if got := record(makeKey(own, "P")); got.Revision != original.Revision || fmt.Sprint(got.Row[kpiHistoryMin]) != "1.25" {
			t.Fatalf("failed audit changed revision or bounds: %v", got.Row)
		}
		if err := db.EnsureAuditSchema(ctx); err != nil {
			t.Fatal(err)
		}
		if resp := save("first", own, first, token, "2,1234567", "5.9876543"); !resp.OK {
			t.Fatalf("save own KPI row via form-event: %s", resp.Error)
		}
		expectError(save("first", own, first, token, "2", "5"), "Строка KPI изменилась")
		saved := record(makeKey(own, "P"))
		if saved.Revision == original.Revision || fmt.Sprint(saved.Row[kpiHistoryMin]) != "2.1234567" ||
			fmt.Sprint(saved.Row[kpiHistoryMax]) != "5.9876543" {
			t.Fatalf("wrong persisted bounds: %v", saved.Row)
		}
		for _, key := range []storage.InfoRegEditKey{makeKey(own, "Other"), makeKey(other, "P")} {
			if fmt.Sprint(record(key).Row[kpiHistoryMin]) != "1.25" {
				t.Fatal("neighbor or foreign row changed")
			}
		}
		assertInfoRegRowCount(t, db, ir, 3)
		audit, err := db.AuditByRecord(ctx, ir.Name, own)
		if err != nil || len(audit) != 1 || audit[0].UserID != finance.ID || audit[0].Action != "update" {
			t.Fatalf("audit expected one update for the authenticated actor: %#v %v", audit, err)
		}
	})
}
