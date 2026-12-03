package access

import (
	"strings"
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
		bid := &metadata.Entity{Name: "Bid", Kind: metadata.KindDocument, Fields: []metadata.Field{
			targetField,
			{Name: "Bid", Type: metadata.FieldTypeString, RefEntity: "Bid"},
		}}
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
		lookup := entitySliceLookup{bid, dialog, message}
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
			bidValues := map[string]any{"Dialog": c.left}
			if c.want {
				bidValues["Bid"] = bidID
			}
			if err := db.Upsert(ctx, bid.Name, bidID, bidValues, bid); err != nil {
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
		table := metadata.InfoRegTableName(register.Name)
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM "+table+" WHERE "+condition, args...).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("unaliased row filter matched %d rows, want 1", count)
		}
	})
}

func TestSameReferencePolicyComparesPlain1CGUIDsWithTypedPaths(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		branch := &metadata.Entity{Name: "ArchiveBranch", Kind: metadata.KindCatalog}
		direction := &metadata.Entity{Name: "ArchiveDirection", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Branch", Type: metadata.FieldTypeString, RefEntity: branch.Name},
			{Name: "Direction", Type: metadata.FieldTypeString},
		}}
		reg := &metadata.InfoRegister{Name: "ArchiveScope", Dimensions: []metadata.Field{
			{Name: "Marker", Type: metadata.FieldTypeString},
		}, Resources: []metadata.Field{
			{Name: "Branch", Type: metadata.FieldTypeString},
			{Name: "Direction", Type: metadata.FieldTypeString},
		}}
		if err := db.Migrate(ctx, []*metadata.Entity{branch, direction}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{reg}); err != nil {
			t.Fatal(err)
		}
		source := storage.InfoRegisterPredicateEntity(reg)
		lookup := entitySliceLookup{branch, direction}
		policy := auth.RowPolicy{Field: "Direction.Branch", TextReference: direction.Name,
			SameReference: "Branch", SameReferenceTextTarget: branch.Name}
		rule, err := compilePolicy(policy, lintUser(), source, lookup, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []auth.RowPolicy{
			{Field: "Direction.Branch", TextReference: direction.Name, SameReference: "Branch"},
			{Field: "Direction.Branch", TextReference: direction.Name, SameReference: "Branch", SameReferenceTextTarget: direction.Name},
			{Field: "Branch", Op: "empty", SameReferenceTextTarget: branch.Name},
		} {
			if err := ValidatePolicyWithLookup(bad, source, lookup); err == nil {
				t.Fatalf("invalid policy accepted: %+v", bad)
			}
		}

		lpc, spb := uuid.New(), uuid.New()
		lpcDirection, spbDirection, noBranch := uuid.New(), uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{lpc, spb} {
			if err := db.Upsert(ctx, branch.Name, id, nil, branch); err != nil {
				t.Fatal(err)
			}
		}
		for id, parent := range map[uuid.UUID]any{lpcDirection: lpc, spbDirection: spb, noBranch: nil} {
			fields := map[string]any{"Branch": parent, "Direction": "same column name as the outer key"}
			if err := db.Upsert(ctx, direction.Name, id, fields, direction); err != nil {
				t.Fatal(err)
			}
		}
		resolver := func(meta *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
			row, err := db.GetByID(ctx, meta.Name, id, meta)
			return row, err == nil && row != nil
		}
		for _, c := range []struct {
			marker, branchKey, directionKey string
			want                            bool
		}{
			{"lpc", lpc.String(), lpcDirection.String(), true},
			{"spb", " " + strings.ToUpper(spb.String()) + " ", strings.ToUpper(spbDirection.String()), true},
			{"mismatch", spb.String(), lpcDirection.String(), false},
			{"blank", "", lpcDirection.String(), false},
			{"no-parent", lpc.String(), noBranch.String(), false},
			{"missing-direction", lpc.String(), uuid.NewString(), false},
			{"missing-branch", uuid.NewString(), lpcDirection.String(), false},
			{"malformed", lpc.String(), "{" + lpcDirection.String() + "}", false},
		} {
			row := map[string]any{"Marker": c.marker, "Branch": c.branchKey, "Direction": c.directionKey}
			if got := storage.MatchPredicateWithRefs(row, &rule, resolver); got != c.want {
				t.Fatalf("%s: row match = %t, want %t", c.marker, got, c.want)
			}
			if err := db.InfoRegSet(ctx, reg, map[string]any{"Marker": c.marker}, map[string]any{"Branch": c.branchKey, "Direction": c.directionKey}, nil); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := db.InfoRegList(ctx, reg, storage.RegFilter{RowFilter: &rule})
		found := map[any]bool{}
		for _, row := range rows {
			found[row["Marker"]] = true
		}
		if err != nil || len(rows) != 2 || !found["lpc"] || !found["spb"] {
			t.Fatalf("registry list = %v, %v; wanted two matching branches", rows, err)
		}
	})
}
