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
		visibleBid := &storage.Predicate{
			Field: "Bid", RefEntity: bid, RefPredicate: &storage.Predicate{Field: "Direction", Op: "eq", Value: "allowed"},
		}
		exists := &storage.TablePartExists{Owner: vendor, Part: &part, Scope: visibleBid}
		forbidden := &storage.TablePartExists{Owner: vendor, Part: &part, Scope: &storage.Predicate{Not: visibleBid}}
		exists.Match = func(id uuid.UUID) (bool, error) { return db.HasMatchingTablePart(ctx, exists, id) }
		forbidden.Match = func(id uuid.UUID) (bool, error) { return db.HasMatchingTablePart(ctx, forbidden, id) }
		predicate := &storage.Predicate{TablePartExists: exists}
		allVisible := &storage.Predicate{Not: &storage.Predicate{TablePartExists: forbidden}}
		cases := []struct {
			name       string
			rows       []string
			wantExists bool
			wantAll    bool
		}{
			{"single visible", []string{"allowed"}, true, true},
			{"mixed", []string{"allowed", "other", "allowed"}, true, false},
			{"only foreign", []string{"other"}, false, false},
			{"empty", nil, false, true},
			{"unresolved", []string{"missing"}, false, false},
		}
		for _, tc := range cases {
			id := uuid.New()
			if err := db.Upsert(ctx, vendor.Name, id, nil, vendor); err != nil {
				t.Fatal(err)
			}
			rows := make([]map[string]any, 0, len(tc.rows))
			for _, direction := range tc.rows {
				row := map[string]any{}
				if ref, ok := bids[direction]; ok {
					row["Bid"] = ref
				}
				rows = append(rows, row)
			}
			if err := db.UpsertTablePartRows(ctx, vendor.Name, part.Name, id, rows, part); err != nil {
				t.Fatal(err)
			}
			if got := storage.MatchPredicate(map[string]any{"id": id}, predicate); got != tc.wantExists {
				t.Errorf("%s: card allowed = %v, want %v", tc.name, got, tc.wantExists)
			}
			if got := storage.MatchPredicate(map[string]any{"id": id}, allVisible); got != tc.wantAll {
				t.Errorf("%s: all rows visible = %v, want %v", tc.name, got, tc.wantAll)
			}
		}
		rows, err := db.List(ctx, vendor.Name, vendor, storage.ListParams{RowFilter: predicate, RowFilterEvaluated: true})
		if err != nil || len(rows) != 2 {
			t.Fatalf("list must allow exactly two documents: got %d, %v", len(rows), err)
		}
		rows, err = db.List(ctx, vendor.Name, vendor, storage.ListParams{RowFilter: allVisible, RowFilterEvaluated: true})
		if err != nil || len(rows) != 2 {
			t.Fatalf("list must exclude mixed and unresolved lines: got %d, %v", len(rows), err)
		}
		for _, alias := range []string{"warehouse", "ob_rls_part", "OB_RLS_PART", `"ob_rls_part"`} {
			where, args, _, err := storage.PredicateSQLQualified(db.Dialect(), vendor, allVisible, 1, alias)
			if err != nil {
				t.Fatal(err)
			}
			var visible int
			query := "SELECT COUNT(*) FROM " + metadata.TableName(vendor.Name) + " AS " + alias + " WHERE " + where
			if err := db.QueryRow(ctx, query, args...).Scan(&visible); err != nil {
				t.Fatal(err)
			}
			if visible != 2 {
				t.Errorf("alias %s: got %d visible documents, want 2", alias, visible)
			}
		}
	})
}
