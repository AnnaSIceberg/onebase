package query_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestCatalogHierarchyKeepsQueryScopeAndWildcards(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		catalog := &metadata.Entity{Name: "Группы", Kind: metadata.KindCatalog, Hierarchical: true,
			Fields: []metadata.Field{{Name: "Наименование", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{catalog}); err != nil {
			t.Fatal(err)
		}
		upsert := func(name string, parent uuid.UUID, folder bool) uuid.UUID {
			t.Helper()
			id := uuid.New()
			fields := map[string]any{"Наименование": name, "is_folder": folder}
			if parent != uuid.Nil {
				fields["parent_id"] = parent
			}
			if err := db.Upsert(ctx, catalog.Name, id, fields, catalog); err != nil {
				t.Fatal(err)
			}
			return id
		}
		root := upsert("Уволенные", uuid.Nil, true)
		branch := upsert("Вложенные", root, true)
		branch = upsert("Глубже", branch, true)
		upsert("Бренд-AX-положительный", branch, false)
		upsert("Бренд-AX-скрытый", branch, false)
		upsert("Бренд-AX-чужая-папка", upsert("Уволенные", uuid.Nil, true), false)
		upsert("Бренд-A-непохожий", branch, false)
		compiled, err := query.Compile(`ВЫБРАТЬ Г.Наименование КАК Имя
			ИЗ Справочник.Группы КАК Г
			ГДЕ Г.Ссылка В ИЕРАРХИИ (&Корень)
			  И НРег(Г.Наименование) ПОДОБНО concat("%", НРег(&Маска), "%")`,
			query.CompileOpts{Dialect: db.Dialect(), Entities: []*metadata.Entity{catalog},
				Params: map[string]any{"Корень": root, "Маска": "БР_НД-AX-"},
				RowFilters: map[query.SourceRef]*storage.Predicate{
					{Kind: "catalog", Name: "Группы"}: {Not: &storage.Predicate{Field: "Наименование", Op: "eq", Value: "Бренд-AX-скрытый"}},
				}})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.Query(ctx, compiled.SQL, compiled.Args...)
		if err != nil {
			t.Fatalf("%v\n%s", err, compiled.SQL)
		}
		defer rows.Close()
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if want := []string{"Бренд-AX-положительный"}; !reflect.DeepEqual(names, want) {
			t.Fatalf("got %v, want %v", names, want)
		}
	})
}
