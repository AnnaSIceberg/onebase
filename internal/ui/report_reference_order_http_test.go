package ui

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	report "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/xuri/excelize/v2"
)

func TestReportCatalogGroupOrderHTTPMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		label := metadata.Field{Name: "Description", Type: metadata.FieldTypeString}
		branch := &metadata.Entity{Name: "RankBranch", Kind: metadata.KindCatalog, Presentation: []string{label.Name}, ReportOrderBy: "Code",
			Fields: []metadata.Field{label, {Name: "Code", Type: metadata.FieldTypeString}}}
		direction := &metadata.Entity{Name: "RankDirection", Kind: metadata.KindCatalog, Presentation: []string{label.Name}, ReportOrderBy: "ReportRank",
			Fields: []metadata.Field{label, {Name: "ReportRank", Type: metadata.FieldTypeNumber}}}
		entry := &metadata.Entity{Name: "RankEntry", Kind: metadata.KindDocument, Fields: []metadata.Field{
			{Name: "Branch", Type: "reference:RankBranch", RefEntity: branch.Name},
			{Name: "Direction", Type: "reference:RankDirection", RefEntity: direction.Name},
			{Name: "Amount", Type: metadata.FieldTypeNumber}}}
		entities := []*metadata.Entity{branch, direction, entry}
		if err := db.Migrate(ctx, entities); err != nil {
			t.Fatal(err)
		}
		put := func(entity *metadata.Entity, data map[string]any) uuid.UUID {
			t.Helper()
			id := uuid.New()
			if err := db.Upsert(ctx, entity.Name, id, data, entity); err != nil {
				t.Fatal(err)
			}
			return id
		}
		firstBranch := put(branch, map[string]any{"Description": "Zulu branch", "Code": "002"})
		lastBranch := put(branch, map[string]any{"Description": "Alpha branch", "Code": "010"})
		firstDirection := put(direction, map[string]any{"Description": "Zulu direction", "ReportRank": 2})
		lastDirection := put(direction, map[string]any{"Description": "Alpha direction", "ReportRank": 10})
		put(entry, map[string]any{"Branch": lastBranch, "Direction": lastDirection, "Amount": 7})
		put(entry, map[string]any{"Branch": firstBranch, "Direction": lastDirection, "Amount": 3})
		put(entry, map[string]any{"Branch": firstBranch, "Direction": firstDirection, "Amount": 2})
		rep := &report.Report{Name: "CatalogOrder", Query: "ВЫБРАТЬ Д.Branch КАК Branch, Д.Direction КАК Direction, Д.Amount КАК Amount ИЗ Документ.RankEntry КАК Д",
			Composition: &report.Composition{Groupings: []string{"Branch", "Direction"}, Measures: []report.Measure{{Field: "Amount", Agg: "sum"}},
				Sort: []report.SortKey{{Field: "Branch", Dir: "asc"}, {Field: "Direction", Dir: "asc"}}}}
		pivot := &report.Report{Name: "CatalogOrderPivot", Query: rep.Query,
			Composition: &report.Composition{Groupings: []string{"Branch"}, Columns: []string{"Direction"}, Measures: rep.Composition.Measures}}
		textReport := &report.Report{Name: "CatalogOrderText", Query: "ВЫБРАТЬ Д.Direction.Description КАК Direction, Д.Direction.ReportRank КАК HiddenRank, Д.Amount КАК Amount ИЗ Документ.RankEntry КАК Д",
			Composition: &report.Composition{Groupings: []string{"Direction"}, GroupingOrder: map[string]report.GroupingOrderField{"Direction": {Field: "HiddenRank"}}, Measures: rep.Composition.Measures}}
		reg := runtime.NewRegistry()
		reg.Load(runtime.LoadOptions{Entities: entities, Reports: []*report.Report{rep, pivot, textReport}})
		s := &Server{store: db, reg: reg, interp: interpreter.New(), lockMgr: runtime.NewLockManager(), messages: NewMessageStore(), ops: newOperationLimiter()}
		request := func(reportName, format, settings string) []byte {
			t.Helper()
			params := url.Values{"__run": {"1"}}
			if settings != "" {
				params.Set("__settings", settings)
			}
			r := reqWithChi("GET", "/ui/report/"+reportName+format+"?"+params.Encode(), nil, map[string]string{"name": reportName})
			r = r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{IsAdmin: true}))
			w := httptest.NewRecorder()
			if format == "/excel" {
				s.reportExcel(w, r)
			} else {
				s.reportForm(w, r)
			}
			if w.Code != 200 {
				t.Fatalf("%s %s: %d %.500s", reportName, format, w.Code, w.Body.String())
			}
			return w.Body.Bytes()
		}
		assertOrder := func(result string, expected ...string) {
			t.Helper()
			cursor := 0
			for _, name := range expected {
				i := strings.Index(result[cursor:], name)
				if i < 0 {
					t.Fatalf("missing or out of order %s in %s", name, fmt.Sprint(expected))
				}
				cursor += i + len(name)
			}
		}
		page := string(request(rep.Name, "", ""))
		assertOrder(page, "Zulu branch", "Zulu direction", "Alpha direction", "Alpha branch")
		assertOrder(string(request(pivot.Name, "", "")), "Zulu direction", "Alpha direction", "Zulu branch", "Alpha branch")
		assertOrder(string(request(textReport.Name, "", "")), "Zulu direction", "Alpha direction")

		settings := &report.UserReportSettings{Sort: []report.SortKey{{Field: "Branch", Dir: "asc"}, {Field: "Direction", Dir: "asc"}}}
		raw, err := settings.JSON()
		if err != nil {
			t.Fatal(err)
		}
		assertOrder(string(request(rep.Name, "", raw)), "Alpha branch", "Alpha direction", "Zulu branch", "Alpha direction", "Zulu direction")
		book, err := excelize.OpenReader(bytes.NewReader(request(rep.Name, "/excel", "")))
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()
		rows, err := book.GetRows(book.GetSheetName(0))
		if err != nil {
			t.Fatal(err)
		}
		assertOrder(fmt.Sprint(rows), "Zulu branch", "Zulu direction", "Alpha direction", "Alpha branch")
		if rep.Composition.ReferenceOrder != nil {
			t.Fatal("reference order escaped into shared report metadata")
		}
	})
}

func TestReportSameNameReferenceOrderHTTPMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		direction := &metadata.Entity{Name: "SameNameDirection", Kind: metadata.KindCatalog,
			Presentation: []string{"Caption"}, ReportOrderBy: "ReportRank",
			Fields: []metadata.Field{
				{Name: "Caption", Type: metadata.FieldTypeString},
				{Name: "BranchCode", Type: metadata.FieldTypeString},
				{Name: "ReportRank", Type: metadata.FieldTypeNumber},
			}}
		entry := &metadata.Entity{Name: "SameNameEntry", Kind: metadata.KindDocument,
			Fields: []metadata.Field{
				{Name: "Direction", Type: "reference:SameNameDirection", RefEntity: direction.Name},
				{Name: "Scope", Type: metadata.FieldTypeString},
				{Name: "Block", Type: metadata.FieldTypeString},
				{Name: "Marker", Type: metadata.FieldTypeNumber},
			}}
		entities := []*metadata.Entity{direction, entry}
		if err := db.Migrate(ctx, entities); err != nil {
			t.Fatal(err)
		}
		for _, data := range []struct {
			caption, branch string
			rank            int
		}{{"Shared label", "001", 2}, {"Shared label", "002", 10}, {"Middle label", "001", 5}} {
			id := uuid.New()
			if err := db.Upsert(ctx, direction.Name, id, map[string]any{
				"Caption": data.caption, "BranchCode": data.branch, "ReportRank": data.rank,
			}, direction); err != nil {
				t.Fatal(err)
			}
			if err := db.Upsert(ctx, entry.Name, uuid.New(), map[string]any{
				"Direction": id, "Scope": "Parent group", "Block": "One block", "Marker": data.rank,
			}, entry); err != nil {
				t.Fatal(err)
			}
		}

		const query = "ВЫБРАТЬ Д.Scope КАК Scope, Д.Direction КАК Direction, Д.Direction КАК DirectionID, Д.Block КАК Block, Д.Marker КАК Marker ИЗ Документ.SameNameEntry КАК Д"
		for _, tc := range []struct {
			name  string
			spec  report.Composition
			query string
			want  []string
		}{
			{"references", report.Composition{Groupings: []string{"Scope", "Direction"}, ReferenceGroupings: []string{"Direction"}}, query, []string{"2", "5", "10"}},
			{"compound", report.Composition{Groupings: []string{"Direction", "Block"}, GroupingLevels: [][]string{{"Direction", "Block"}}, ReferenceGroupings: []string{"Direction"}}, query, []string{"2", "5", "10"}},
			{"projected_uuid", report.Composition{Groupings: []string{"Direction"}, GroupingKeys: map[string]string{"Direction": "DirectionID"}}, query, []string{"2", "5", "10"}},
			{"pivot_rows", report.Composition{Groupings: []string{"Direction"}, ReferenceGroupings: []string{"Direction"}, Columns: []string{"Block"}}, query, []string{"2", "5", "10"}},
			{"text_labels", report.Composition{Groupings: []string{"Direction"}}, query, []string{"12", "5"}},
			{"text_projection", report.Composition{Groupings: []string{"Direction"}, GroupingOrder: map[string]report.GroupingOrderField{"Direction": {Field: "HiddenRank"}}},
				"ВЫБРАТЬ Д.Direction.Caption КАК Direction, Д.Direction.ReportRank КАК HiddenRank, Д.Marker КАК Marker ИЗ Документ.SameNameEntry КАК Д", []string{"12", "5"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tc.spec.Measures = []report.Measure{{Field: "Marker", Agg: "sum"}}
				rep := &report.Report{Name: "SameNameOrder", Query: tc.query, Composition: &tc.spec}
				reg := runtime.NewRegistry()
				reg.Load(runtime.LoadOptions{Entities: entities, Reports: []*report.Report{rep}})
				s := &Server{store: db, reg: reg, interp: interpreter.New(), lockMgr: runtime.NewLockManager(), messages: NewMessageStore(), ops: newOperationLimiter()}
				r := reqWithChi("GET", "/ui/report/SameNameOrder/excel", nil, map[string]string{"name": rep.Name})
				r = r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{IsAdmin: true}))
				w := httptest.NewRecorder()
				s.reportExcel(w, r)
				if w.Code != 200 {
					t.Fatalf("HTTP %d: %.400s", w.Code, w.Body.String())
				}
				book, err := excelize.OpenReader(bytes.NewReader(w.Body.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				defer book.Close()
				rows, err := book.GetRows(book.GetSheetName(0))
				if err != nil {
					t.Fatal(err)
				}
				var marks []string
				for _, row := range rows {
					if len(row) > 1 && (strings.Contains(row[0], "Shared label") || strings.Contains(row[0], "Middle label")) {
						marks = append(marks, row[1])
					}
				}
				if !slices.Equal(marks, tc.want) {
					t.Fatalf("got order %v, want %v; sheet %v", marks, tc.want, rows)
				}
			})
		}
	})
}
