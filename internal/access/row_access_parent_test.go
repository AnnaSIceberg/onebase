package access_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestParentReferencePolicyMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		catalog := &metadata.Entity{Name: "Участники", Kind: metadata.KindCatalog, Hierarchical: true,
			Fields: []metadata.Field{{Name: "Scope", Type: metadata.FieldTypeString}}}
		lookup := testEntityLookup{catalog.Name: catalog}
		policy := auth.RowPolicy{Field: "PARENT_ID.Scope", Op: "eq", Value: auth.RowValue{Literal: "ЛПЦ"}}
		if err := access.ValidatePolicyWithLookup(policy, catalog, lookup); err != nil {
			t.Fatal(err)
		}
		flat := *catalog
		flat.Hierarchical = false
		if err := access.ValidatePolicyWithLookup(policy, &flat, lookup); err == nil {
			t.Fatal("a flat catalog accepted a parent path")
		}
		user := &auth.User{Roles: []*auth.Role{{Permissions: auth.Permission{
			Catalogs:  map[string][]string{catalog.Name: {"read"}},
			RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{catalog.Name: {"read": policy}}},
		}}}}
		dec, err := access.DecideWithLookup(user, "catalog", catalog.Name, "read", catalog, lookup)
		if err != nil || dec.Predicate == nil || dec.Predicate.Field != "parent_id" {
			t.Fatalf("DecideWithLookup: %+v, %v", dec, err)
		}
		if err := db.Migrate(ctx, []*metadata.Entity{catalog}); err != nil {
			t.Fatal(err)
		}
		localFolder, foreignFolder := uuid.New(), uuid.New()
		local, foreign, root := uuid.New(), uuid.New(), uuid.New()
		for _, seed := range []struct {
			id     uuid.UUID
			fields map[string]any
		}{
			{localFolder, map[string]any{"is_folder": true, "Scope": "ЛПЦ"}},
			{foreignFolder, map[string]any{"is_folder": true, "Scope": "МСК"}},
			{local, map[string]any{"parent_id": localFolder.String(), "Scope": "СПБ"}},
			{foreign, map[string]any{"parent_id": foreignFolder.String(), "Scope": "ЛПЦ"}},
			{root, map[string]any{"Scope": "ЛПЦ"}},
		} {
			if err := db.Upsert(ctx, catalog.Name, seed.id, seed.fields, catalog); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := db.List(ctx, catalog.Name, catalog, storage.ListParams{
			Limit: 100, RowFilter: dec.Predicate, RowFilterEvaluated: true,
		})
		if err != nil || len(rows) != 1 || rows[0]["id"] != local.String() {
			t.Fatalf("filtered list: %+v, %v", rows, err)
		}
		resolver := func(entity *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
			row, err := db.GetByID(ctx, entity.Name, id, entity)
			return row, err == nil && row != nil
		}
		for _, id := range []uuid.UUID{local, foreign, root, localFolder, foreignFolder} {
			row, err := db.GetByID(ctx, catalog.Name, id, catalog)
			if err != nil {
				t.Fatal(err)
			}
			if got := storage.MatchPredicateWithRefs(row, dec.Predicate, resolver); got != (id == local) {
				t.Fatalf("loaded row %s allowed=%t", id, got)
			}
		}
	})
}
