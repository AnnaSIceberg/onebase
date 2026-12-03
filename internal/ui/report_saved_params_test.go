package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestReportFormSavedBranchAndAssignedDirections(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		own, other := uuid.New(), uuid.New()
		f := newCardFixtureTyped(t, db, "reference:Филиалы", own, other)
		branches := f.s.reg.GetEntity("Филиалы")
		directions := &metadata.Entity{Name: "Направления", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Филиал", Type: "reference:Филиалы", RefEntity: branches.Name},
		}}
		assignments := metadata.TablePart{Name: "Направления", Fields: []metadata.Field{
			{Name: "Направление", Type: "reference:Направления", RefEntity: directions.Name},
		}}
		f.card.TableParts = []metadata.TablePart{assignments}
		entities := []*metadata.Entity{f.card, f.orders, branches, directions}
		if err := db.Migrate(f.ctx, entities); err != nil {
			t.Fatal(err)
		}
		d1, d2, d3 := uuid.New(), uuid.New(), uuid.New()
		for direction, branch := range map[uuid.UUID]uuid.UUID{d1: own, d2: own, d3: other} {
			if err := db.Upsert(f.ctx, directions.Name, direction, map[string]any{"Филиал": branch}, directions); err != nil {
				t.Fatal(err)
			}
		}
		assign := func(ids ...uuid.UUID) {
			t.Helper()
			rows := make([]map[string]any, len(ids))
			for i, id := range ids {
				rows[i] = map[string]any{"Направление": id}
			}
			if err := db.UpsertTablePartRows(f.ctx, f.card.Name, assignments.Name, f.cardID, rows, assignments); err != nil {
				t.Fatal(err)
			}
		}
		rep := &report.Report{Name: "AssignedBranches", Query: "ВЫБРАТЬ 1 КАК Число",
			Params: []report.Param{{Name: "Филиал", Type: "reference:Филиалы", SaveInPreset: true,
				DefaultIfUserCard: &report.UserCardDefault{CopyReference: true, UserCard: auth.UserCardSource{
					Catalog: f.card.Name, AccountField: "Учётка", TablePart: assignments.Name, Column: "Направление.Филиал", CompleteSet: true,
				}}}},
			Variants: []report.ReportVariant{{Name: "LPC", ParamDefaults: map[string]string{"Филиал": other.String()}}},
		}
		f.s.reg.Load(runtime.LoadOptions{Entities: entities, Reports: []*report.Report{rep}})
		f.user.Roles[0].Permissions.Catalogs = map[string][]string{branches.Name: {"read"}}
		f.user.Roles[0].Permissions.Reports = map[string][]string{rep.Name: {"run"}}

		path := "/ui/report/assignedbranches"
		selected := regexp.MustCompile(`<option value="([0-9a-f-]{36})"[^>]* selected`)
		assertForm := func(query, want string) {
			t.Helper()
			w := f.request(http.MethodGet, path+query, nil)
			body := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(body, `name="__preset_action" value="save_as"`) {
				t.Fatalf("form %s: %d, controls=%v", query, w.Code, strings.Contains(body, "save_as"))
			}
			var got string
			if match := selected.FindStringSubmatch(body); match != nil {
				got = match[1]
			}
			if got != want {
				t.Fatalf("branch %s: %q, want %q", query, got, want)
			}
		}

		assign(d1, d2)
		assertForm("", own.String())
		assertForm("?__variant=LPC", other.String())
		assign(d1, d3)
		assertForm("", "")
		assign()
		assertForm("", "")

		assign(d3)
		w := f.request(http.MethodPost, path+"/settings/save", url.Values{
			"__preset_action": {"save_as"}, "__preset_name": {"My variant"},
			"__preset_default": {"1"}, "__variant": {"LPC"}, "Филиал": {own.String()},
		})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("save: %d %s", w.Code, w.Body.String())
		}
		preset, err := db.GetDefaultReportPreset(f.ctx, rep.Name, f.user.Login)
		if err != nil || preset == nil {
			t.Fatalf("default preset: %v, %v", preset, err)
		}
		assertForm("", own.String())
		assertForm("?__variant=", other.String())
		assertForm("?__variant=LPC&__preset=__standard", other.String())
		if w := f.request(http.MethodGet, fmt.Sprintf("%s?__preset=%s", path, preset.ID), nil); w.Code != http.StatusOK {
			t.Fatalf("named variant: %d", w.Code)
		}

		f.user.Roles[0].Permissions.RowAccess.Catalogs = map[string]auth.RowPolicies{
			branches.Name: {"read": {Field: "id", Op: "in", Value: auth.RowValue{UserCard: &rep.Params[0].DefaultIfUserCard.UserCard}}},
		}
		assertForm("", other.String())
		w = f.request(http.MethodPost, path+"/settings/save", url.Values{
			"__preset_action": {"save_as"}, "__preset_name": {"Forbidden branch"}, "Филиал": {own.String()},
		})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("saving an unavailable branch: %d", w.Code)
		}
	})
}
