package ui

import (
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/dsl/ast"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestTabularViewSizeOption(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		for _, tc := range []struct {
			name     string
			limit    int
			external bool
			row      string
			want     int
		}{
			{name: "default limit", row: "7000", want: 500},
			{name: "built-in can opt in", limit: 250_000, row: "7000", want: 303},
			{name: "external uses default", limit: 250_000, external: true, row: "7000", want: 500},
			{name: "hard limit", limit: 250_000, row: "9000", want: 500},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s, user, rep := tabularFixture(t, db)
				rep.TabularViewCells, rep.External = tc.limit, tc.external
				program := mustParse(t, "Функция Build()\nД=Новый ТабличныйДокумент;\nД.Ячейка("+tc.row+",31).Значение=42;\nВозврат Д;\nКонецФункции")
				s.reg.Load(runtime.LoadOptions{Reports: []*reportpkg.Report{rep}, Programs: map[string]*ast.Program{rep.Name: program}})
				got := tabularHTTP(s, user, "own-wide-sheet", "POST", "/ui/report/"+rep.Name, nil)
				if got.Code != tc.want {
					t.Fatalf("generate: got %d want %d: %s", got.Code, tc.want, got.Body.String())
				}
				if tc.want != 303 {
					if !strings.Contains(got.Body.String(), "табличный документ превышает предел просмотра") {
						t.Fatalf("unexpected error: %s", got.Body.String())
					}
					return
				}
				path := got.Header().Get("Location")
				result := s.tabularResults.items[strings.TrimPrefix(path, "/ui/tabular/")]
				if result == nil || result.viewCells != 217_000 {
					t.Fatal("wrong rectangle or missing snapshot")
				}
				other := tabularHTTP(s, user, "other-wide-sheet", "GET", path, nil)
				if other.Code != 404 {
					t.Fatalf("another session got %d", other.Code)
				}
			})
		}
	})
}
