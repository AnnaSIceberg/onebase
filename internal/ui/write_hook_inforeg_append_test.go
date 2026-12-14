package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/ast"
	"github.com/ivantit66/onebase/internal/entityservice"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestWriteHookInfoRegAppend(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		target := &metadata.Entity{Name: "Target", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Owner", Type: metadata.FieldTypeString}}}
		ref := metadata.Field{Name: "Target", Type: "reference:Target", RefEntity: target.Name}
		document := &metadata.Entity{
			Name: "Correction", Kind: metadata.KindDocument,
			Fields:                 []metadata.Field{ref, {Name: "Mode", Type: metadata.FieldTypeString}},
			WriteHookInfoRegAppend: &metadata.WriteHookInfoRegAppend{Register: "Changes", Reference: ref.Name},
		}
		ir := &metadata.InfoRegister{Name: "Changes", Dimensions: []metadata.Field{ref, {Name: "Key", Type: metadata.FieldTypeString}},
			Resources: []metadata.Field{{Name: "Details", Type: metadata.FieldTypeString}}}
		entities := []*metadata.Entity{target, document}
		s := newSubmitTestServerOn(t, db, entities)
		s.entitySvc = s.newEntityService(nil)
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{ir}); err != nil {
			t.Fatal(err)
		}
		s.reg.Load(runtime.LoadOptions{Entities: entities, InfoRegs: []*metadata.InfoRegister{ir}, Programs: map[string]*ast.Program{
			document.Name: mustParse(t, `Процедура OnWrite() Экспорт
    R = РегистрыСведений.Changes.СоздатьМенеджерЗаписи();
    R.Target = this.Target;
    R.Key = "saved";
    R.Details = this.Mode;
    Если this.Mode = "rollback" Тогда R.Key = "undo"; КонецЕсли;
    Если this.Mode = "ordinary" Тогда R.Записать(); Возврат; КонецЕсли;
    ДобавитьЗаписьИзХука(R);
    Если this.Mode = "rollback" Тогда ВызватьИсключение("rollback requested"); КонецЕсли;
КонецПроцедуры`),
		}})
		ownID, foreignID := uuid.New(), uuid.New()
		for id, owner := range map[uuid.UUID]string{ownID: "u", foreignID: "other"} {
			if err := db.Upsert(ctx, target.Name, id, map[string]any{"Наименование": owner, "Owner": owner}, target); err != nil {
				t.Fatal(err)
			}
		}
		user := dslRLSTestUser("u", target.Name, "read")
		user.Roles[0].Permissions.Documents = map[string][]string{document.Name: {"read", "write", "create"}}
		actor := auth.ContextWithUser(ctx, user)
		router := chi.NewRouter()
		s.Mount(router)
		req := httptest.NewRequest(http.MethodPost, "/ui/document/Correction/new",
			strings.NewReader(url.Values{"Target": {ownID.String()}, "Mode": {"initial"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req.WithContext(actor))
		if resp.Code != http.StatusSeeOther {
			t.Fatalf("save HTTP status %d, want %d", resp.Code, http.StatusSeeOther)
		}
		for _, test := range []struct {
			mode   string
			target uuid.UUID
			want   string
		}{
			{"collision", ownID, "ключ записи уже существует"},
			{"foreign", foreignID, "доступ"},
			{"ordinary", ownID, "доступ"},
			{"rollback", ownID, "rollback requested"},
		} {
			id := uuid.New()
			result, err := s.entitySvc.Save(actor, entityservice.SaveRequest{
				Entity: document, ID: id, IsNew: true,
				Fields: map[string]any{"Target": test.target.String(), "Mode": test.mode},
			})
			if err != nil || !strings.Contains(strings.ToLower(result.DSLError), test.want) {
				t.Fatalf("%s: DSL error %q, storage error %v", test.mode, result.DSLError, err)
			}
		}
		rows, err := db.InfoRegList(ctx, ir, storage.RegFilter{})
		if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]["Details"]) != "initial" {
			t.Fatalf("expected the original event only, got %v, %v", rows, err)
		}
		documents, err := db.List(ctx, document.Name, document, storage.ListParams{})
		if err != nil || len(documents) != 1 {
			t.Fatalf("expected one persisted document, got %d, %v", len(documents), err)
		}
	})
}

func TestWriteHookInfoRegAppendCatalogSelf(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		ref := metadata.Field{Name: "Master", Type: "reference:Master", RefEntity: "Master"}
		other := ref
		other.Name = "Other"
		master := &metadata.Entity{Name: "Master", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Owner", Type: metadata.FieldTypeString},
				{Name: "Mode", Type: metadata.FieldTypeString}, other},
			WriteHookInfoRegAppend: &metadata.WriteHookInfoRegAppend{Register: "Rates", Reference: ref.Name, Source: "self"},
		}
		ir := &metadata.InfoRegister{Name: "Rates", Dimensions: []metadata.Field{ref, {Name: "Direction", Type: metadata.FieldTypeString}},
			Resources: []metadata.Field{{Name: "Rate", Type: metadata.FieldTypeString}}}
		entities := []*metadata.Entity{master}
		s := newSubmitTestServerOn(t, db, entities)
		s.entitySvc = s.newEntityService(nil)
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{ir}); err != nil {
			t.Fatal(err)
		}
		s.reg.Load(runtime.LoadOptions{Entities: entities, InfoRegs: []*metadata.InfoRegister{ir}, Programs: map[string]*ast.Program{
			master.Name: mustParse(t, `Процедура OnWrite() Экспорт
    R = РегистрыСведений.Rates.СоздатьМенеджерЗаписи();
    R.Master = this.Ссылка;
    R.Direction = "HD";
    R.Rate = "35";
    Если this.Mode = "foreign" Тогда R.Master = this.Other; КонецЕсли;
    Если this.Mode = "ordinary" Тогда R.Записать(); Возврат; КонецЕсли;
    ДобавитьЗаписьИзХука(R);
    R.Direction = "OB";
    ДобавитьЗаписьИзХука(R);
    Если this.Mode = "rollback" Тогда ВызватьИсключение("rollback requested"); КонецЕсли;
КонецПроцедуры`),
		}})
		ownID, otherID := uuid.New(), uuid.New()
		if err := db.Upsert(ctx, master.Name, otherID, map[string]any{"Наименование": "other", "Owner": "u"}, master); err != nil {
			t.Fatal(err)
		}
		actor := auth.ContextWithUser(ctx, dslRLSTestUser("u", master.Name, "read", "write", "create"))
		for _, test := range []struct {
			mode  string
			id    uuid.UUID
			isNew bool
			want  string
		}{
			{"initial", ownID, true, ""},
			{"collision", ownID, false, "ключ записи уже существует"},
			{"foreign", uuid.New(), true, "доступ"},
			{"ordinary", uuid.New(), true, "доступ"},
			{"rollback", uuid.New(), true, "rollback requested"},
		} {
			result, err := s.entitySvc.Save(actor, entityservice.SaveRequest{
				Entity: master, ID: test.id, IsNew: test.isNew,
				Fields: map[string]any{"Наименование": "test", "Owner": "u", "Mode": test.mode, "Other": otherID.String()},
			})
			if err != nil || (test.want == "" && result.DSLError != "") || !strings.Contains(strings.ToLower(result.DSLError), test.want) {
				t.Fatalf("%s: DSL error %q, want %q, storage error %v", test.mode, result.DSLError, test.want, err)
			}
		}
		masters, err := db.List(ctx, master.Name, master, storage.ListParams{})
		if err != nil || len(masters) != 2 {
			t.Fatalf("want only the original and the successful master, got %v, %v", masters, err)
		}
		rows, err := db.InfoRegList(ctx, ir, storage.RegFilter{})
		if err != nil || len(rows) != 2 {
			t.Fatalf("expected two initial rates, got %v, %v", rows, err)
		}
		for _, row := range rows {
			_, refID, ok := uuidFromValue(row["Master"])
			if !ok || refID != ownID || fmt.Sprint(row["Rate"]) != "35" {
				t.Fatalf("unexpected rate: %v", row)
			}
		}
	})
}
