package access_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
	"gopkg.in/yaml.v3"
)

func TestUniqueCatalogKeyRejectsAmbiguousOwners(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		key := metadata.Field{Name: "ExternalKey", Type: metadata.FieldTypeString}
		card := &metadata.Entity{Name: "KeyOwner", Kind: metadata.KindCatalog, Fields: []metadata.Field{key}}
		reg := &metadata.InfoRegister{Name: "OperatorState",
			Dimensions: []metadata.Field{{Name: "Label", Type: metadata.FieldTypeString}},
			Resources:  []metadata.Field{{Name: "Operator", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{card}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{reg}); err != nil {
			t.Fatal(err)
		}
		for _, k := range []struct {
			value   string
			deleted bool
		}{
			{"own", false}, {"\u00a0own\t", false},
			{"team", false}, {"team", true}, {"\t ", false},
		} {
			id := uuid.New()
			if err := db.Upsert(ctx, card.Name, id, map[string]any{"ExternalKey": k.value}, card); err != nil {
				t.Fatal(err)
			}
			if k.deleted {
				if err := db.MarkForDeletion(ctx, card.Name, id, true); err != nil {
					t.Fatal(err)
				}
			}
		}

		var policy auth.RowPolicy
		if err := yaml.Unmarshal([]byte("field: Operator\nunique_catalog_key: {catalog: KeyOwner, field: ExternalKey}\n"), &policy); err != nil {
			t.Fatal(err)
		}
		entity := storage.InfoRegisterPredicateEntity(reg)
		lookup := testEntityLookup{card.Name: card}
		if err := access.ValidatePolicyWithLookup(policy, entity, lookup); err != nil {
			t.Fatal(err)
		}
		bad := policy
		bad.Not = &policy
		if err := access.ValidatePolicyWithLookup(bad, entity, lookup); err == nil {
			t.Fatal("duplicate key check accepted a conflicting selector")
		}

		roles := []*auth.Role{{Permissions: auth.Permission{
			InfoRegs:  map[string][]string{reg.Name: {"read", "write"}},
			RowAccess: auth.RowAccess{InfoRegs: map[string]auth.RowPolicies{reg.Name: {"read": policy, "write": policy}}},
		}}}
		user := &auth.User{ID: uuid.NewString(), Roles: roles}
		var predicates []*storage.Predicate
		for _, op := range []string{"read", "write"} {
			decision, err := access.DecideWithContext(ctx, user, "inforeg", reg.Name, op, entity,
				access.DecisionContext{Lookup: lookup, TableParts: db})
			if err != nil || !decision.Allowed || decision.Predicate == nil {
				t.Fatalf("%s scope: %+v, %v", op, decision, err)
			}
			predicates = append(predicates, decision.Predicate)
		}
		for _, row := range []struct {
			label, value string
			allowed      bool
		}{
			{"ambiguous", "own", false}, {"archived copy", "team", true},
			{"blank", "", false}, {"missing", "unknown", false},
		} {
			r := map[string]any{"Operator": row.value}
			if err := db.InfoRegSet(ctx, reg, map[string]any{"Label": row.label}, r, nil); err != nil {
				t.Fatal(err)
			}
			for _, predicate := range predicates {
				if storage.MatchPredicate(r, predicate) != row.allowed {
					t.Errorf("unexpected record match for %q", row.label)
				}
			}
		}
		list, err := db.InfoRegList(ctx, reg, storage.RegFilter{RowFilter: predicates[0]})
		if err != nil || len(list) != 1 || list[0]["Label"] != "archived copy" {
			t.Fatalf("unexpected scoped list %+v, %v", list, err)
		}
	})
}
