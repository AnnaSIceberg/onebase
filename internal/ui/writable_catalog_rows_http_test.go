package ui

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/processor"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestWritableCatalogRowsFormEventHTTP(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		name := &metadata.Entity{Name: "AdName", Kind: metadata.KindCatalog}
		ad := &metadata.Entity{Name: "Ad", Kind: metadata.KindCatalog, Hierarchical: true,
			Fields: []metadata.Field{
				{Name: "Name", Type: "reference:AdName", RefEntity: name.Name},
				{Name: "Branch", Type: metadata.FieldTypeString},
			}}
		s := newSubmitTestServerOn(t, db, []*metadata.Entity{name, ad})
		own, other, free, folder, missing := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{own, other, free, folder} {
			if err := db.Upsert(t.Context(), name.Name, id, nil, name); err != nil {
				t.Fatal(err)
			}
		}
		for _, record := range []map[string]any{
			{"Name": own, "Branch": "Local"},
			{"Name": other, "Branch": "Other"},
			{"Name": folder, "Branch": "Local", "is_folder": true},
		} {
			if err := db.Upsert(t.Context(), ad.Name, uuid.New(), record, ad); err != nil {
				t.Fatal(err)
			}
		}

		form := processorExecutionForm(&metadata.FormElement{
			Kind: metadata.FormElementButton, Name: "Check",
			Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Check"},
		})
		form.ProgramAST = mustParse(t, fmt.Sprintf(`Процедура Check()
Ид = Новый Массив;
Ид.Добавить("%s");
Ид.Добавить("%s");
Ид.Добавить("%s");
Ид.Добавить("%s");
Ид.Добавить("%s");
Ид.Добавить("%s");
Доступные = ДоступныеДляЗаписиСтрокиСправочника("AdName", Ид);
Для Каждого Ссылка Из Доступные Цикл
    Сообщить(Ссылка);
КонецЦикла;
КонецПроцедуры`, own, other, free, folder, missing, own))
		proc := &processor.Processor{Name: "CheckWritableRows", Forms: []*metadata.FormModule{form}}
		s.reg.LoadProcessors([]*processor.Processor{proc})
		router := chi.NewRouter()
		router.Post("/ui/processor/{name}/form-event", s.handleProcessorFormEvent)
		adRead := auth.RowPolicy{Field: "Branch", Op: "eq", Value: auth.RowValue{Literal: "Local"}}
		nameWrite := auth.RowPolicy{Field: "id", LinkedCatalog: &auth.RowLinkedDocument{
			Name: ad.Name, Fields: []string{"Name"}, RecordsOnly: true,
		}}
		limited := &auth.Role{Name: "ScopedAds", Permissions: auth.Permission{
			Catalogs:   map[string][]string{name.Name: {"read", "update"}, ad.Name: {"read"}},
			Processors: map[string][]string{proc.Name: {"run"}},
			RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
				name.Name: {"write": nameWrite}, ad.Name: {"read": adRead},
			}},
		}}
		extra := &auth.Role{Name: "EditAll", Permissions: auth.Permission{
			Catalogs: map[string][]string{name.Name: {"update"}},
		}}
		reader := &auth.Role{Name: "ReadOnly", Permissions: auth.Permission{
			Catalogs: map[string][]string{name.Name: {"read"}}, Processors: map[string][]string{proc.Name: {"run"}},
		}}
		for _, tc := range []struct {
			label string
			roles []*auth.Role
			want  []uuid.UUID
		}{
			{"scoped", []*auth.Role{limited}, []uuid.UUID{own}},
			{"combined", []*auth.Role{limited, extra}, []uuid.UUID{own, other, free, folder}},
			{"read-only", []*auth.Role{reader}, nil},
		} {
			t.Run(tc.label, func(t *testing.T) {
				r := httptest.NewRequest("POST", "/ui/processor/CheckWritableRows/form-event", strings.NewReader(processorClickBody("Check").Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r = r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: uuid.NewString(), Roles: tc.roles}))
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, r)
				resp := decodeFormEventResponse(t, rec.Body.Bytes())
				if !resp.OK || len(resp.Messages) != len(tc.want) {
					t.Fatalf("response: %+v", resp)
				}
				got := map[string]bool{}
				for _, message := range resp.Messages {
					got[message] = true
				}
				for _, id := range tc.want {
					if !got[id.String()] {
						t.Errorf("no message for %s in %v", id, resp.Messages)
					}
				}
			})
		}
	})
}
