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
		station := &metadata.Entity{Name: "ScopeStation", Kind: metadata.KindCatalog,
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
		rule := auth.RowPolicy{Field: "id", LinkedCatalog: &auth.RowLinkedDocument{Name: station.Name, Fields: []string{"Line"}}}
		predicate, err := compilePolicy(rule, user, line, dc.Lookup, rowLinkCompiler(ctx, user, dc, line, "read", false))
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
		} {
			id := uuid.New()
			if err := db.Upsert(ctx, line.Name, id, nil, line); err != nil {
				t.Fatal(err)
			}
			for _, branch := range fixture.branches {
				if err := db.Upsert(ctx, station.Name, uuid.New(), map[string]any{"Line": id, "Branch": branch}, station); err != nil {
					t.Fatal(err)
				}
			}
			if got := storage.MatchPredicateWithRefs(map[string]any{"id": id}, &predicate, nil); got != fixture.visible {
				t.Fatalf("direct card for %v = %t, want %t", fixture.branches, got, fixture.visible)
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

func TestLinkedCatalogReferencesKeepRegisterScopeInSelectedBranch(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		group := &metadata.Entity{Name: "MarketGroup", Kind: metadata.KindCatalog}
		branch := &metadata.Entity{Name: "MarketBranch", Kind: metadata.KindCatalog}
		groupField := metadata.Field{Name: "Group", Type: "reference:MarketGroup", RefEntity: group.Name}
		branchField := metadata.Field{Name: "Branch", Type: "reference:MarketBranch", RefEntity: branch.Name}
		direction := &metadata.Entity{Name: "MarketDirection", Kind: metadata.KindCatalog, Fields: []metadata.Field{branchField}}
		campaign := &metadata.Entity{Name: "MarketCampaign", Kind: metadata.KindCatalog, Hierarchical: true, Fields: []metadata.Field{
			groupField, branchField, {Name: "Direction", Type: "reference:MarketDirection", RefEntity: direction.Name},
			{Name: "Team", Type: metadata.FieldTypeString},
		}}
		reg := &metadata.InfoRegister{Name: "MarketGroupOrder", Dimensions: []metadata.Field{branchField, groupField}}
		if err := db.Migrate(ctx, []*metadata.Entity{group, branch, direction, campaign}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{reg}); err != nil {
			t.Fatal(err)
		}
		upsert := func(meta *metadata.Entity, values map[string]any) uuid.UUID {
			t.Helper()
			id := uuid.New()
			if err := db.Upsert(ctx, meta.Name, id, values, meta); err != nil {
				t.Fatal(err)
			}
			return id
		}
		lpc, neighboring := upsert(branch, nil), upsert(branch, nil)
		localDir := upsert(direction, map[string]any{"Branch": lpc})
		foreignDir := upsert(direction, map[string]any{"Branch": neighboring})
		shared, onlyForeign, unassigned := upsert(group, nil), upsert(group, nil), upsert(group, nil)
		upsert(campaign, map[string]any{"Group": shared, "Branch": lpc, "Direction": localDir, "Team": "alpha"})
		upsert(campaign, map[string]any{"Group": shared, "Branch": lpc, "Direction": localDir, "Team": "beta"})
		upsert(campaign, map[string]any{"Group": shared, "Branch": lpc, "Direction": foreignDir, "Team": "beta"})
		upsert(campaign, map[string]any{"Group": onlyForeign, "Direction": foreignDir, "Team": "beta"})
		upsert(campaign, map[string]any{"Group": unassigned, "Team": "beta", "is_folder": true})

		lookup := entitySliceLookup{group, branch, direction, campaign}
		dc := DecisionContext{Lookup: lookup, LinkedDocuments: db}
		source := storage.InfoRegisterPredicateEntity(reg)
		rule := auth.RowPolicy{Field: "Group", LinkedCatalog: &auth.RowLinkedDocument{
			Name: campaign.Name, Fields: []string{"Group"}, RecordsOnly: true,
			References: []auth.RowLinkedCatalogReference{
				{Source: "Branch", Target: "Branch", WhenEmpty: "Branch"},
				{Source: "Branch", Target: "Direction.Branch", WhenEmpty: "Direction"},
			},
		}}
		expected := []struct {
			branch, group uuid.UUID
			teams         map[string]bool
		}{
			{lpc, shared, map[string]bool{"alpha": true, "beta": true}},
			{neighboring, shared, nil},
			{lpc, onlyForeign, nil},
			{neighboring, onlyForeign, map[string]bool{"beta": true}},
			{lpc, unassigned, nil},
		}
		for _, fixture := range expected {
			if err := db.InfoRegSet(ctx, reg, map[string]any{"Branch": fixture.branch, "Group": fixture.group}, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		for _, team := range []string{"alpha", "beta"} {
			user := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{{
				Name: team,
				Permissions: auth.Permission{Catalogs: map[string][]string{campaign.Name: {"read"}},
					RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
						campaign.Name: {"read": {Field: "Team", Op: "eq", Value: auth.RowValue{Literal: team}}},
					}}},
			}}}
			for _, operation := range []string{"read", "write", "delete"} {
				predicate, err := compilePolicy(rule, user, source, lookup, rowLinkCompiler(ctx, user, dc, source, operation, false))
				if err != nil {
					t.Fatal(err)
				}
				rows, err := db.InfoRegList(ctx, reg, storage.RegFilter{RowFilter: &predicate})
				if err != nil {
					t.Fatal(err)
				}
				for _, fixture := range expected {
					want := fixture.teams[team]
					row := map[string]any{"Branch": fixture.branch, "Group": fixture.group}
					if got := storage.MatchPredicateWithRefs(row, &predicate, nil); got != want {
						t.Fatalf("%s %s direct match for %v = %t, want %t", team, operation, row, got, want)
					}
					found := false
					for _, stored := range rows {
						if stored["Branch"] == fixture.branch.String() && stored["Group"] == fixture.group.String() {
							found = true
						}
					}
					if found != want {
						t.Fatalf("%s %s SQL match for %v = %t, want %t", team, operation, row, found, want)
					}
				}
			}
		}
	})
}
