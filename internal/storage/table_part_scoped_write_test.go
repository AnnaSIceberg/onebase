package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestTablePartScopedWritePreservesHiddenRows(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		areas := &metadata.Entity{Name: "Areas", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Scope", Type: metadata.FieldTypeString}}}
		costs := metadata.TablePart{Name: "Costs", ReadRowsByReference: "Area", WriteVisibleRows: true,
			Fields: []metadata.Field{{Name: "Area", Type: "reference:Areas", RefEntity: areas.Name},
				{Name: "Note", Type: metadata.FieldTypeString}}}
		ads := &metadata.Entity{Name: "Ads", Kind: metadata.KindCatalog, TableParts: []metadata.TablePart{costs}}
		if err := db.Migrate(ctx, []*metadata.Entity{areas, ads}); err != nil {
			t.Fatal(err)
		}
		local, foreign, parent := uuid.New(), uuid.New(), uuid.New()
		for id, scope := range map[uuid.UUID]string{local: "mine", foreign: "other"} {
			if err := db.Upsert(ctx, areas.Name, id, map[string]any{"Scope": scope}, areas); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Upsert(ctx, ads.Name, parent, nil, ads); err != nil {
			t.Fatal(err)
		}
		row := func(area uuid.UUID, note string) map[string]any { return map[string]any{"Area": area, "Note": note} }
		if err := db.UpsertTablePartRows(ctx, ads.Name, costs.Name, parent,
			[]map[string]any{row(local, "before"), row(foreign, "keep")}, costs); err != nil {
			t.Fatal(err)
		}
		filter := &storage.Predicate{Field: "Area", RefEntity: areas,
			RefPredicate: &storage.Predicate{Field: "Scope", Op: "eq", Value: "mine"}}
		hidden := func() string {
			var id string
			query := fmt.Sprintf("SELECT CAST(id AS TEXT) FROM %s WHERE строка=2 AND note='keep'", metadata.TablePartTableName(ads.Name, costs.Name))
			if err := db.QueryRow(ctx, query).Scan(&id); err != nil {
				t.Fatal(err)
			}
			return id
		}
		before := hidden()
		save := func(rows ...map[string]any) error {
			return db.WithTxScope(ctx, func(tx context.Context) error {
				return db.ReplaceVisibleTablePartRows(tx, ads.Name, parent, rows, costs, filter)
			})
		}
		if err := save(row(local, "update"), row(local, "add")); err != nil {
			t.Fatal(err)
		}
		read := func(want ...string) {
			got, err := db.GetTablePartRows(ctx, ads.Name, costs.Name, parent, costs)
			if err != nil || len(got) != len(want) {
				t.Fatalf("rows: %+v, %v", got, err)
			}
			for i, note := range want {
				if got[i]["Note"] != note {
					t.Fatalf("row %d: %+v", i, got[i])
				}
			}
			if hidden() != before {
				t.Fatal("hidden row identity changed")
			}
		}
		read("update", "keep", "add")
		if err := save(row(local, "would replace"), row(foreign, "reject")); err == nil {
			t.Fatal("accepted out-of-scope replacement")
		}
		read("update", "keep", "add")
		if err := save(); err != nil {
			t.Fatal(err)
		}
		read("keep")
	})
}
