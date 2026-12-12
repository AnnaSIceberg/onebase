package storage_test

import (
	"strings"
	"testing"
	"time"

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

func TestDatedLinkedInfoRegisterSelectsLatestBeforeFiltering(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("MSK", 3*60*60)
	t.Cleanup(func() { time.Local = local })
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		master := &metadata.Entity{Name: "DatedMaster", Kind: metadata.KindCatalog}
		key := metadata.Field{Name: "Master", Type: metadata.FieldTypeString, RefEntity: master.Name}
		direction := metadata.Field{Name: "Direction", Type: metadata.FieldTypeString}
		history := &metadata.InfoRegister{Name: "DatedAssignments", Periodic: true,
			Dimensions: []metadata.Field{key}, Resources: []metadata.Field{direction}}
		source := &metadata.InfoRegister{Name: "DatedRecords", Periodic: true,
			Dimensions: []metadata.Field{key}, Resources: []metadata.Field{direction}}
		if err := db.Migrate(ctx, []*metadata.Entity{master}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{history, source}); err != nil {
			t.Fatal(err)
		}
		moved, legacy := uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{moved, legacy} {
			if err := db.Upsert(ctx, master.Name, id, nil, master); err != nil {
				t.Fatal(err)
			}
		}
		before := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		first := before.AddDate(0, 1, 0)
		transfer := first.Add(time.Minute)
		movedKey := map[string]any{"Master": moved}
		if err := db.InfoRegSet(ctx, history, movedKey, map[string]any{"Direction": "own"}, &first); err != nil {
			t.Fatal(err)
		}
		if err := db.InfoRegSet(ctx, history, movedKey, map[string]any{"Direction": "foreign"}, &transfer); err != nil {
			t.Fatal(err)
		}
		if db.Dialect().Name() == "sqlite" {
			legacyFirst := first.In(time.Local).Format("2006-01-02 15:04:05")
			legacyTransfer := transfer.In(time.Local).Format("2006-01-02T15:04:05")
			_, err := db.Exec(ctx, "UPDATE "+metadata.InfoRegTableName(history.Name)+
				" SET period = CASE WHEN direction = 'own' THEN ? ELSE ? END", legacyFirst, legacyTransfer)
			if err != nil {
				t.Fatal(err)
			}
		}
		own := &storage.Predicate{Field: "Direction", Op: "eq", Value: "own"}
		link := &storage.LinkedInfoRegister{Register: history, Link: key, AtField: "period", Scope: own, WhenMissing: own}
		link.MatchAt = func(id uuid.UUID, at any) (*bool, error) {
			return db.LinkedInfoRegisterMatchAt(ctx, link, id, at)
		}
		rule := &storage.Predicate{Field: "Master", LinkedInfoRegister: link}
		cases := []struct {
			master    uuid.UUID
			date      time.Time
			direction string
			allowed   bool
		}{
			{moved, before, "foreign", false},
			{moved, first, "foreign", true},
			{moved, transfer.Add(-time.Second), "foreign", true},
			{moved, transfer, "own", false},
			{moved, transfer.AddDate(0, 0, 1), "own", false},
			{legacy, first, "own", true},
			{legacy, transfer, "foreign", false},
		}
		for _, c := range cases {
			dims := map[string]any{"Master": c.master}
			if err := db.InfoRegSet(ctx, source, dims, map[string]any{"Direction": c.direction}, &c.date); err != nil {
				t.Fatal(err)
			}
			row := map[string]any{"Master": c.master, "period": c.date, "Direction": c.direction}
			if allowed := storage.MatchPredicateWithRefs(row, rule, nil); allowed != c.allowed {
				t.Errorf("%s on %s: row permission = %t, want %t", c.master, c.date, allowed, c.allowed)
			}
			row["period"] = c.date.In(time.FixedZone("MSK", 3*60*60)).Format(time.RFC3339Nano)
			if allowed := storage.MatchPredicateWithRefs(row, rule, nil); allowed != c.allowed {
				t.Errorf("%s on %s: permission for RFC3339 argument = %t, want %t", c.master, row["period"], allowed, c.allowed)
			}
			if db.Dialect().Name() == "sqlite" {
				row["period"] = c.date.In(time.Local).Format("2006-01-02 15:04:05")
				if allowed := storage.MatchPredicateWithRefs(row, rule, nil); allowed != c.allowed {
					t.Errorf("%s on %s: permission for local period = %t, want %t", c.master, row["period"], allowed, c.allowed)
				}
			}
			allowed, err := db.InfoRegExactMatchesRowFilter(ctx, source, dims, &c.date, rule)
			if err != nil || allowed != c.allowed {
				t.Errorf("%s on %s: exact SQL permission = %t, want %t (error: %v)", c.master, c.date, allowed, c.allowed, err)
			}
		}
		count, err := db.InfoRegCount(ctx, source, storage.RegFilter{RowFilter: rule})
		if err != nil || count != 3 {
			t.Fatalf("want three authorized records, got %d (error: %v)", count, err)
		}
	})
}

func TestTypedLinkedInfoRegisterFiltersCatalogRows(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		house := &metadata.Entity{Name: "House", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Draft", Type: metadata.FieldTypeBool},
		}}
		linkField := metadata.Field{Name: "House", Type: metadata.FieldTypeString, RefEntity: house.Name}
		register := &metadata.InfoRegister{Name: "Addresses", Dimensions: []metadata.Field{
			linkField, {Name: "Branch", Type: metadata.FieldTypeString},
		}}
		if err := db.Migrate(ctx, []*metadata.Entity{house}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{register}); err != nil {
			t.Fatal(err)
		}
		own, foreign, unlinked := uuid.New(), uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{own, foreign, unlinked} {
			if err := db.Upsert(ctx, house.Name, id, map[string]any{"Draft": id != own}, house); err != nil {
				t.Fatal(err)
			}
		}
		for _, record := range []struct {
			house  uuid.UUID
			branch string
		}{{own, "own"}, {own, "shared"}, {foreign, "other"}} {
			if err := db.InfoRegSet(ctx, register,
				map[string]any{"House": record.house, "Branch": record.branch}, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		link := &storage.LinkedInfoRegister{Register: register, Link: linkField, TypedKey: true,
			Scope: &storage.Predicate{Field: "Branch", Op: "eq", Value: "own"}}
		link.Match = func(id uuid.UUID) (bool, error) { return db.HasLinkedInfoRegister(ctx, link, id) }
		rule := &storage.Predicate{Field: "id", LinkedInfoRegister: link}
		params := storage.ListParams{RowFilter: rule}
		count, err := db.CountList(ctx, house.Name, house, params)
		if err != nil || count != 1 {
			t.Fatalf("catalog count = %d, %v; want 1", count, err)
		}
		for _, id := range []uuid.UUID{own, foreign, unlinked} {
			visible, err := db.ListContainsID(ctx, house.Name, house, id, params)
			if err != nil || visible != (id == own) {
				t.Fatalf("SQL membership for %s = %t, %v", id, visible, err)
			}
			if got := storage.MatchPredicateWithRefs(map[string]any{"id": id}, rule, nil); got != (id == own) {
				t.Fatalf("row membership for %s = %t", id, got)
			}
		}
		link.WhenMissing = &storage.Predicate{Field: "Draft", Op: "eq", Value: true}
		link.MatchIfPresent = func(id uuid.UUID) (*bool, error) {
			return db.LinkedInfoRegisterMatchIfPresent(ctx, link, id)
		}
		count, err = db.CountList(ctx, house.Name, house, params)
		if err != nil || count != 2 {
			t.Fatalf("catalog count with drafts = %d, %v; want 2", count, err)
		}
		for _, id := range []uuid.UUID{own, foreign, unlinked} {
			want := id != foreign
			visible, err := db.ListContainsID(ctx, house.Name, house, id, params)
			if err != nil || visible != want {
				t.Fatalf("draft SQL membership for %s = %t, %v; want %t", id, visible, err, want)
			}
			row := map[string]any{"id": id, "Draft": id != own}
			if got := storage.MatchPredicateWithRefs(row, rule, nil); got != want {
				t.Fatalf("draft row membership for %s = %t; want %t", id, got, want)
			}
		}
	})
}
