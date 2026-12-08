package access

import (
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestLinkedCatalogOnlyReturnsLinesWithVisibleStations(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		line := &metadata.Entity{Name: "ScopeLine", Kind: metadata.KindCatalog}
		station := &metadata.Entity{Name: "ScopeStation", Kind: metadata.KindCatalog, Hierarchical: true,
			Fields: []metadata.Field{
				{Name: "Line", Type: "reference:ScopeLine", RefEntity: line.Name},
				{Name: "Branch", Type: metadata.FieldTypeString},
			}}
		if err := db.Migrate(ctx, []*metadata.Entity{line, station}); err != nil {
			t.Fatal(err)
		}
		user := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{{
			Name: "RKC",
			Permissions: auth.Permission{
				Catalogs: map[string][]string{station.Name: {"read"}, line.Name: {"read"}},
				RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
					station.Name: {"read": {Field: "Branch", Op: "eq", Value: auth.RowValue{Literal: "LPC"}}},
				}},
			},
		}}}
		dc := DecisionContext{Lookup: entitySliceLookup{line, station}, LinkedDocuments: db}
		rule := auth.RowPolicy{Field: "id", LinkedCatalog: &auth.RowLinkedDocument{Name: station.Name, Fields: []string{"Line"}, RecordsOnly: true}}
		predicate, err := compilePolicy(rule, user, line, dc.Lookup, rowLinkCompiler(ctx, user, dc, line, "read", false))
		if err != nil {
			t.Fatal(err)
		}
		write, err := compilePolicy(rule, user, line, dc.Lookup, rowLinkCompiler(ctx, user, dc, line, "write", false))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{}
		for _, fixture := range []struct {
			branches []string
			visible  bool
		}{
			{[]string{"LPC"}, true},
			{[]string{"MSK", "SPB"}, false},
			{[]string{"MSK", "LPC"}, true},
			{[]string{"SPB"}, false},
			{nil, false},
			{[]string{"LPC-folder"}, false},
		} {
			id := uuid.New()
			if err := db.Upsert(ctx, line.Name, id, nil, line); err != nil {
				t.Fatal(err)
			}
			for _, branch := range fixture.branches {
				fields := map[string]any{"Line": id, "Branch": branch}
				if branch == "LPC-folder" {
					fields["Branch"] = "LPC"
					fields["is_folder"] = true
				}
				if err := db.Upsert(ctx, station.Name, uuid.New(), fields, station); err != nil {
					t.Fatal(err)
				}
			}
			if got := storage.MatchPredicateWithRefs(map[string]any{"id": id}, &predicate, nil); got != fixture.visible {
				t.Fatalf("direct card for %v = %t, want %t", fixture.branches, got, fixture.visible)
			}
			if got := storage.MatchPredicateWithRefs(map[string]any{"id": id}, &write, nil); got != fixture.visible {
				t.Fatalf("write access via catalogs %v = %t, want %t", fixture.branches, got, fixture.visible)
			}
			if fixture.visible {
				want[id.String()] = true
			}
		}
		sql, args, _, err := storage.PredicateSQL(db.Dialect(), line, &predicate, 1)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.Query(ctx, "SELECT id FROM "+metadata.TableName(line.Name)+" WHERE "+sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			if !want[id.String()] {
				t.Fatalf("list returned unrelated line %s", id)
			}
			delete(want, id.String())
		}
		if err := rows.Err(); err != nil || len(want) != 0 {
			t.Fatalf("unreturned visible lines = %v, error %v", want, err)
		}

		denied := &auth.User{ID: user.ID, Roles: []*auth.Role{{Name: "NoStation"}}}
		scope, err := compilePolicy(rule, denied, line, dc.Lookup, rowLinkCompiler(ctx, denied, dc, line, "read", false))
		if err != nil || !scope.Deny {
			t.Fatalf("line policy without permission to station = %+v, %v", scope, err)
		}
	})
}
