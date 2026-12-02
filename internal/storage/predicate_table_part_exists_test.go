package storage_test

import (
	"context"
	"maps"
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

func TestTablePartOwnerValueMatchesTrimSpace(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		key := metadata.Field{Name: "Key", Type: metadata.FieldTypeString}
		part := metadata.TablePart{
			Name:   "Branches",
			Fields: []metadata.Field{{Name: "Branch", Type: metadata.FieldTypeString}},
		}
		owner := &metadata.Entity{Name: "ScopeConnection", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{key}, TableParts: []metadata.TablePart{part}}
		rate := &metadata.Entity{Name: "ScopeRate", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Base", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{owner, rate}); err != nil {
			t.Fatal(err)
		}
		exists := &storage.TablePartExists{Owner: owner, Part: &part, OwnerValueField: &key,
			Scope: &storage.Predicate{Field: "Branch", Op: "eq", Value: "own"}}
		exists.MatchOwnerValue = func(value string) (bool, error) {
			return db.HasMatchingTablePartValue(ctx, exists, value)
		}
		predicate := &storage.Predicate{Field: "Base", TablePartExists: exists}
		cases := []struct {
			value, name, branch string
			deleted, visible    bool
		}{
			{"МСК", "\tМСК\r\n", "own", false, true},
			{"СПБ", "\u00A0СПБ\u3000", "own", false, true},
			{"Регионы", "Регионы", "foreign", false, false},
			{"Архив", "\u0085Архив\u2028", "own", true, false},
			{"", "\t \u202F", "own", false, false},
			{"Ремонт Деталей", "\u2007Ремонт Деталей ", "own", false, true},
			{"РемонтДеталей", "\u2007Ремонт Деталей ", "own", false, false},
		}
		want := make(map[string]bool)
		for _, tc := range cases {
			ownerID := uuid.New()
			if err := db.Upsert(ctx, owner.Name, ownerID, map[string]any{"Key": tc.name}, owner); err != nil {
				t.Fatal(err)
			}
			if err := db.UpsertTablePartRows(ctx, owner.Name, part.Name, ownerID,
				[]map[string]any{{"Branch": tc.branch}}, part); err != nil {
				t.Fatal(err)
			}
			if tc.deleted {
				if err := db.MarkForDeletion(ctx, owner.Name, ownerID, true); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Upsert(ctx, rate.Name, uuid.New(), map[string]any{"Base": tc.value}, rate); err != nil {
				t.Fatal(err)
			}
			if tc.visible {
				want[tc.value] = true
			}
		}
		for _, tc := range cases {
			match, err := db.HasMatchingTablePartValue(ctx, exists, tc.value)
			if err != nil || match != tc.visible {
				t.Errorf("value %q: match = %v, want %v, error %v", tc.value, match, tc.visible, err)
			}
		}
		rows, err := db.List(ctx, rate.Name, rate, storage.ListParams{RowFilter: predicate, RowFilterEvaluated: true})
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]bool)
		for _, row := range rows {
			got[row["Base"].(string)] = true
		}
		if !maps.Equal(got, want) {
			t.Errorf("visible values = %v, want %v", got, want)
		}
	})
}
