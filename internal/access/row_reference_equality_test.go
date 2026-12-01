package access

import (
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestSameReferencePolicyChecksPersistedProvenance(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		dialog := &metadata.Entity{Name: "Dialog", Kind: metadata.KindCatalog}
		targetField := metadata.Field{Name: "Dialog", Type: metadata.FieldTypeString, RefEntity: dialog.Name}
		bid := &metadata.Entity{Name: "Bid", Kind: metadata.KindDocument, Fields: []metadata.Field{targetField}}
		// An intermediate relation can have a column named like the outer key.
		bid.Fields = append(bid.Fields, metadata.Field{Name: "Bid", Type: metadata.FieldTypeString, RefEntity: bid.Name})
		message := &metadata.Entity{Name: "Message", Kind: metadata.KindCatalog, Fields: []metadata.Field{targetField}}
		register := &metadata.InfoRegister{Name: "PhotoLinks", Dimensions: []metadata.Field{
			{Name: "Bid", Type: metadata.FieldTypeString, RefEntity: bid.Name},
			{Name: "Message", Type: metadata.FieldTypeString, RefEntity: message.Name},
		}}
		if err := db.Migrate(ctx, []*metadata.Entity{dialog, bid, message}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{register}); err != nil {
			t.Fatal(err)
		}
		lookup := scopedLookup{entities: map[string]*metadata.Entity{bid.Name: bid, dialog.Name: dialog, message.Name: message}}
		source := storage.InfoRegisterPredicateEntity(register)
		check := auth.RowPolicy{Field: "Bid.Dialog", SameReference: "Message.Dialog"}
		rule, err := compilePolicy(check, lintUser(), source, lookup, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []auth.RowPolicy{
			{Field: "Bid.Dialog", SameReference: "Message"},
			{Field: "Bid.Dialog", SameReference: "Message.Missing"},
			{Field: "Bid.Dialog", SameReference: "Message.Dialog", Value: auth.RowValue{Literal: "mixed"}},
		} {
			if err := ValidatePolicyWithLookup(bad, source, lookup); err == nil {
				t.Fatalf("invalid path accepted: %+v", bad)
			}
		}
		same, neighbor := uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{same, neighbor} {
			if err := db.Upsert(ctx, dialog.Name, id, nil, dialog); err != nil {
				t.Fatal(err)
			}
		}
		resolver := func(meta *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
			row, err := db.GetByID(ctx, meta.Name, id, meta)
			return row, err == nil && row != nil
		}
		var expected uuid.UUID
		for _, c := range []struct {
			left, right any
			want        bool
		}{{same, same, true}, {neighbor, same, false}, {nil, nil, false}} {
			bidID, messageID := uuid.New(), uuid.New()
			if err := db.Upsert(ctx, bid.Name, bidID, map[string]any{"Dialog": c.left}, bid); err != nil {
				t.Fatal(err)
			}
			if err := db.Upsert(ctx, message.Name, messageID, map[string]any{"Dialog": c.right}, message); err != nil {
				t.Fatal(err)
			}
			rows := map[string]any{"Bid": bidID, "Message": messageID}
			if got := storage.MatchPredicateWithRefs(rows, &rule, resolver); got != c.want {
				t.Fatalf("row match = %t, want %t", got, c.want)
			}
			if err := db.InfoRegSet(ctx, register, rows, nil, nil); err != nil {
				t.Fatal(err)
			}
			if c.want {
				expected = bidID
				if err := db.Upsert(ctx, bid.Name, bidID, map[string]any{"Bid": bidID, "Dialog": c.left}, bid); err != nil {
					t.Fatal(err)
				}
				missing := func(meta *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
					if meta == dialog {
						return nil, false
					}
					return resolver(meta, id)
				}
				if storage.MatchPredicateWithRefs(rows, &rule, missing) {
					t.Fatal("references to a missing target granted access")
				}
			}
		}
		rows, err := db.InfoRegList(ctx, register, storage.RegFilter{RowFilter: &rule})
		if err != nil || len(rows) != 1 || rows[0]["Bid"] != expected.String() {
			t.Fatalf("registry list = %v, %v; wanted bid %v", rows, err, expected)
		}
		condition, args, _, err := storage.PredicateSQL(db.Dialect(), source, &rule, 1)
		if err != nil {
			t.Fatal(err)
		}
		var count int
		err = db.QueryRow(ctx, "SELECT COUNT(*) FROM "+metadata.InfoRegTableName(register.Name)+" WHERE "+condition, args...).Scan(&count)
		if err != nil || count != 1 {
			t.Fatalf("unaliased row filter matched %d with error %v, want 1", count, err)
		}
	})
}
