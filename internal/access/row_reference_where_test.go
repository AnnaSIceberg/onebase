package access_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
	"gopkg.in/yaml.v3"
)

type referenceWhereTestCard struct{}

func (referenceWhereTestCard) ReadUserCardSource(context.Context, storage.UserCardDescriptor, string) (storage.UserCardValue, error) {
	return storage.UserCardValue{Available: true, Values: []any{"mine"}}, nil
}

func TestInfoRegisterWriteChecksOwnerTablePart(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		externalKey := metadata.Field{Name: "ExternalKey", Type: metadata.FieldTypeString}
		direction := metadata.Field{Name: "Direction", Type: metadata.FieldTypeString}
		part := metadata.TablePart{Name: "Directions", Fields: []metadata.Field{direction}}
		owner := &metadata.Entity{Name: "StateOwner", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{externalKey}, TableParts: []metadata.TablePart{part}}
		reg := &metadata.InfoRegister{Name: "OwnerState",
			Dimensions: []metadata.Field{{Name: "OperatorKey", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{owner}); err != nil {
			t.Fatal(err)
		}
		for _, fixture := range []struct {
			key, direction string
		}{
			{"own", "mine"}, {"foreign", "other"}, {"unassigned", ""},
		} {
			id := uuid.New()
			if err := db.Upsert(ctx, owner.Name, id, map[string]any{"ExternalKey": fixture.key}, owner); err != nil {
				t.Fatal(err)
			}
			if fixture.direction != "" {
				rows := []map[string]any{{"Direction": fixture.direction}}
				if err := db.UpsertTablePartRows(ctx, owner.Name, part.Name, id, rows, part); err != nil {
					t.Fatal(err)
				}
			}
		}

		var policy auth.RowPolicy
		if err := yaml.Unmarshal([]byte(`table_part_exists:
  name: Directions
  where: {field: Direction, op: eq, value: {literal: mine}}
  owner_value: {catalog: StateOwner, source_field: OperatorKey, owner_field: ExternalKey}
`), &policy); err != nil {
			t.Fatal(err)
		}
		user := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{{Permissions: auth.Permission{
			InfoRegs:  map[string][]string{reg.Name: {"write"}},
			RowAccess: auth.RowAccess{InfoRegs: map[string]auth.RowPolicies{reg.Name: {"write": policy}}},
		}}}}
		target := storage.InfoRegisterPredicateEntity(reg)
		dc := access.DecisionContext{Lookup: testEntityLookup{owner.Name: owner}, TableParts: db}
		decision, err := access.DecideWithContext(ctx, user, "inforeg", reg.Name, "write", target, dc)
		if err != nil || !decision.Allowed || decision.Predicate == nil {
			t.Fatalf("write scope: %+v, %v", decision, err)
		}
		for _, key := range []string{"own", "foreign", "unassigned", "missing"} {
			if got := storage.MatchPredicate(map[string]any{"OperatorKey": key}, decision.Predicate); got != (key == "own") {
				t.Errorf("write allowed for %q: %t", key, got)
			}
		}
	})
}

func TestReferenceWhereTypedKeyAndTablePartMatrix(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		part := metadata.TablePart{Name: "Details", Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}}
		source := &metadata.Entity{Name: "ScopeOrder", Kind: metadata.KindDocument, TableParts: []metadata.TablePart{part}}
		entries := &metadata.InfoRegister{Name: "ScopeLog", Dimensions: []metadata.Field{{Name: "Label", Type: metadata.FieldTypeString}},
			Resources: []metadata.Field{{Name: "DocumentKey", Type: metadata.FieldTypeString}}}
		target := storage.InfoRegisterPredicateEntity(entries)
		staff := &metadata.Entity{Name: "Staff", Kind: metadata.KindCatalog,
			Fields:     []metadata.Field{{Name: "Account", Type: "reference:_users", RefEntity: "_users"}},
			TableParts: []metadata.TablePart{{Name: "Directions", Fields: part.Fields}}}
		lookup := testEntityLookup{source.Name: source, staff.Name: staff}
		var policy auth.RowPolicy
		if err := yaml.Unmarshal([]byte(`field: DocumentKey
text_reference: Документ.ScopeOrder
reference_where:
  all:
    - table_part_exists:
        name: Details
        where: &in_scope
          field: Direction
          op: in
          value:
            user_card: {catalog: Staff, account_field: Account, table_part: Directions, column: Direction}
    - not:
        table_part_exists:
          name: Details
          where: {not: *in_scope}
`), &policy); err != nil {
			t.Fatal(err)
		}
		if err := access.ValidatePolicyWithLookup(policy, target, lookup); err != nil {
			t.Fatal(err)
		}
		invalid := policy
		invalid.Op = "eq"
		if err := access.ValidatePolicyWithLookup(invalid, target, lookup); err == nil {
			t.Fatal("reference_where accepted a conflicting operation")
		}

		user := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{{Permissions: auth.Permission{
			InfoRegs:  map[string][]string{entries.Name: {"read"}},
			RowAccess: auth.RowAccess{InfoRegs: map[string]auth.RowPolicies{entries.Name: {"read": policy}}},
		}}}}
		dc := access.DecisionContext{Lookup: lookup, Resolver: referenceWhereTestCard{}, TableParts: db}
		dec, err := access.DecideWithContext(ctx, user, "inforeg", entries.Name, "read", target, dc)
		if err != nil || !dec.Allowed || dec.Predicate == nil {
			t.Fatalf("scope decision: %+v, %v", dec, err)
		}
		if err := db.Migrate(ctx, []*metadata.Entity{source}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{entries}); err != nil {
			t.Fatal(err)
		}
		own := uuid.New()
		for _, seed := range []struct {
			id         uuid.UUID
			label      string
			directions []string
		}{
			{own, "own", []string{"mine"}},
			{uuid.New(), "foreign", []string{"foreign"}},
			{uuid.New(), "mixed", []string{"mine", "foreign"}},
			{uuid.New(), "empty", nil},
			{uuid.New(), "missing-direction", []string{"mine", ""}},
		} {
			if err := db.Upsert(ctx, source.Name, seed.id, nil, source); err != nil {
				t.Fatal(err)
			}
			rows := make([]map[string]any, 0, len(seed.directions))
			for _, direction := range seed.directions {
				rows = append(rows, map[string]any{"Direction": direction})
			}
			if err := db.UpsertTablePartRows(ctx, source.Name, part.Name, seed.id, rows, part); err != nil {
				t.Fatal(err)
			}
			key := map[string]any{"DocumentKey": "Документ.ScopeOrder:" + seed.id.String()}
			if err := db.InfoRegSet(ctx, entries, map[string]any{"Label": seed.label}, key, nil); err != nil {
				t.Fatal(err)
			}
			resolver := func(entity *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
				row, err := db.GetByID(ctx, entity.Name, id, entity)
				return row, err == nil && row != nil
			}
			if got := storage.MatchPredicateWithRefs(key, dec.Predicate, resolver); got != (seed.id == own) {
				t.Errorf("%s read=%t", seed.label, got)
			}
		}
		if err := db.InfoRegSet(ctx, entries, map[string]any{"Label": "wrong-type"}, map[string]any{
			"DocumentKey": "Документ.Other:" + own.String(),
		}, nil); err != nil {
			t.Fatal(err)
		}
		listed, err := db.InfoRegList(ctx, entries, storage.RegFilter{RowFilter: dec.Predicate})
		if err != nil || len(listed) != 1 || listed[0]["Label"] != "own" {
			t.Fatalf("scoped history list: %+v, %v", listed, err)
		}
	})
}
