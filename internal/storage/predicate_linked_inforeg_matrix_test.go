package storage_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestLinkedInfoRegisterPredicateSQLAndRowMatch(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		message := &metadata.Entity{Name: "Message", Kind: metadata.KindCatalog}
		linkField := metadata.Field{Name: "Message", Type: metadata.FieldTypeString, RefEntity: message.Name}
		links := &metadata.InfoRegister{Name: "PhotoLinks", Dimensions: []metadata.Field{
			linkField, {Name: "Direction", Type: metadata.FieldTypeString},
		}}
		keys := &metadata.InfoRegister{Name: "PhotoCache", Dimensions: []metadata.Field{
			{Name: "Label", Type: metadata.FieldTypeString},
		}, Resources: []metadata.Field{{Name: "MessageKey", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{message}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{links, keys}); err != nil {
			t.Fatal(err)
		}
		shared, foreign := uuid.New(), uuid.New()
		for _, record := range []struct {
			id        uuid.UUID
			direction string
		}{{shared, "own"}, {shared, "neighbor"}, {foreign, "neighbor"}} {
			if err := db.Upsert(ctx, message.Name, record.id, nil, message); err != nil {
				t.Fatal(err)
			}
			if err := db.InfoRegSet(ctx, links, map[string]any{
				"Message": record.id, "Direction": record.direction,
			}, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		link := &storage.LinkedInfoRegister{Register: links, Link: linkField,
			Scope: &storage.Predicate{Field: "Direction", Op: "eq", Value: "own"}}
		link.Match = func(id uuid.UUID) (bool, error) { return db.HasLinkedInfoRegister(ctx, link, id) }
		rule := &storage.Predicate{Field: "MessageKey", LinkedInfoRegister: link}
		cases := []struct {
			label string
			key   any
			want  bool
		}{
			{"shared", shared.String(), true},
			{"historic", " " + strings.ToUpper(shared.String()) + " ", true},
			{"braced", "{" + shared.String() + "}", false},
			{"foreign", foreign.String(), false},
			{"unlinked", uuid.NewString(), false},
			{"invalid", "invalid", false},
			{"empty", nil, false},
		}
		for _, c := range cases {
			dims := map[string]any{"Label": c.label}
			row := map[string]any{"MessageKey": c.key}
			if err := db.InfoRegSet(ctx, keys, dims, row, nil); err != nil {
				t.Fatal(err)
			}
			if allowed := storage.MatchPredicateWithRefs(row, rule, nil); allowed != c.want {
				t.Errorf("%s: row permission = %t", c.label, allowed)
			}
		}
		rows, err := db.InfoRegList(ctx, keys, storage.RegFilter{RowFilter: rule})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0]["Label"] == rows[1]["Label"] {
			t.Fatalf("scope should keep both shared-key rows once: %v", rows)
		}
		for _, row := range rows {
			if label := row["Label"]; label != "shared" && label != "historic" {
				t.Errorf("unexpected cache row: %s", label)
			}
		}
	})
}
