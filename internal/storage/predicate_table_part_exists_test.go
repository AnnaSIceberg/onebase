package storage_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestTablePartExistsAgreesForListAndCard(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		bid := &metadata.Entity{
			Name: "ScopeBid", Kind: metadata.KindDocument,
			Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}},
		}
		part := metadata.TablePart{
			Name:   "Claims",
			Fields: []metadata.Field{{Name: "Bid", Type: "reference:ScopeBid", RefEntity: bid.Name}},
		}
		vendor := &metadata.Entity{Name: "ScopeVendor", Kind: metadata.KindDocument, TableParts: []metadata.TablePart{part}}
		if err := db.Migrate(ctx, []*metadata.Entity{bid, vendor}); err != nil {
			t.Fatal(err)
		}
		bids := make(map[string]uuid.UUID)
		for _, direction := range []string{"allowed", "other"} {
			bids[direction] = uuid.New()
			if err := db.Upsert(ctx, bid.Name, bids[direction], map[string]any{"Direction": direction}, bid); err != nil {
				t.Fatal(err)
			}
		}
		exists := &storage.TablePartExists{
			Owner: vendor, Part: &part, Scope: &storage.Predicate{
				Field: "Bid", RefEntity: bid, RefPredicate: &storage.Predicate{Field: "Direction", Op: "eq", Value: "allowed"},
			},
		}
		exists.Match = func(id uuid.UUID) (bool, error) { return db.HasMatchingTablePart(ctx, exists, id) }
		predicate := &storage.Predicate{TablePartExists: exists}
		cases := []struct {
			name string
			rows []string
			want bool
		}{
			{"single visible", []string{"allowed"}, true},
			{"multiple visible", []string{"allowed", "other", "allowed"}, true},
			{"only foreign", []string{"other"}, false},
			{"empty", nil, false},
		}
		for _, tc := range cases {
			id := uuid.New()
			if err := db.Upsert(ctx, vendor.Name, id, nil, vendor); err != nil {
				t.Fatal(err)
			}
			rows := make([]map[string]any, 0, len(tc.rows))
			for _, direction := range tc.rows {
				rows = append(rows, map[string]any{"Bid": bids[direction]})
			}
			if err := db.UpsertTablePartRows(ctx, vendor.Name, part.Name, id, rows, part); err != nil {
				t.Fatal(err)
			}
			if got := storage.MatchPredicate(map[string]any{"id": id}, predicate); got != tc.want {
				t.Errorf("%s: card allowed = %v, want %v", tc.name, got, tc.want)
			}
		}
		rows, err := db.List(ctx, vendor.Name, vendor, storage.ListParams{RowFilter: predicate, RowFilterEvaluated: true})
		if err != nil || len(rows) != 2 {
			t.Fatalf("list must allow exactly two documents: got %d, %v", len(rows), err)
		}
	})
}
