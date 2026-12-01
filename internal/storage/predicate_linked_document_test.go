package storage_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestLinkedDocumentReadPredicate(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		call := &metadata.Entity{Name: "CallLink", Kind: metadata.KindDocument}
		field := metadata.Field{Name: "Call", Type: "reference:CallLink", RefEntity: call.Name}
		tp := metadata.TablePart{Name: "Links", Fields: []metadata.Field{field}}
		doc := &metadata.Entity{
			Name: "CaseLink", Kind: metadata.KindDocument,
			Fields: []metadata.Field{field, {Name: "Scope", Type: metadata.FieldTypeString}}, TableParts: []metadata.TablePart{tp},
		}
		recording := &metadata.Entity{Name: "RecordingLink", Kind: metadata.KindCatalog, Fields: []metadata.Field{field}}
		if err := db.Migrate(ctx, []*metadata.Entity{call, doc, recording}); err != nil {
			t.Fatal(err)
		}
		cases := []struct {
			link, scope string
			visible     bool
		}{
			{"header", "allowed", true}, {"part", "allowed", true}, {"header", "denied", false}, {"none", "allowed", false},
		}
		linked := &storage.LinkedDocument{
			Document: doc, Links: []storage.LinkedDocumentPath{{Field: field}, {Field: field, TablePart: &tp}},
			Scope: &storage.Predicate{Field: "Scope", Op: "eq", Value: "allowed"},
		}
		linked.Match = func(id uuid.UUID) (bool, error) { return db.HasLinkedDocument(ctx, linked, id) }
		pred := &storage.Predicate{Field: "Call", LinkedDocument: linked}
		ownID := &storage.Predicate{Field: "id", LinkedDocument: linked}
		sharedFile := uuid.Nil
		for i, tc := range cases {
			callID, docID, recID := uuid.New(), uuid.New(), uuid.New()
			if i == 0 {
				sharedFile = callID
			}
			if err := db.Upsert(ctx, call.Name, callID, nil, call); err != nil {
				t.Fatal(err)
			}
			fields := map[string]any{"Scope": tc.scope}
			if tc.link == "header" {
				fields["Call"] = callID
			}
			if err := db.Upsert(ctx, doc.Name, docID, fields, doc); err != nil {
				t.Fatal(err)
			}
			if tc.link == "part" {
				if err := db.UpsertTablePartRows(ctx, doc.Name, tp.Name, docID, []map[string]any{{"Call": callID}}, tp); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Upsert(ctx, recording.Name, recID, map[string]any{"Call": callID}, recording); err != nil {
				t.Fatal(err)
			}
			if got := storage.MatchPredicate(map[string]any{"Call": callID}, pred); got != tc.visible {
				t.Errorf("direct %s/%s: %v", tc.link, tc.scope, got)
			}
			if got := storage.MatchPredicate(map[string]any{"id": callID}, ownID); got != tc.visible {
				t.Errorf("direct primary key %s/%s: %v", tc.link, tc.scope, got)
			}
		}
		rows, err := db.List(ctx, recording.Name, recording, storage.ListParams{RowFilter: pred, RowFilterEvaluated: true})
		if err != nil || len(rows) != 2 {
			t.Fatalf("list allows two visible links: got %d, %v", len(rows), err)
		}
		rows, err = db.List(ctx, call.Name, call, storage.ListParams{RowFilter: ownID, RowFilterEvaluated: true})
		if err != nil || len(rows) != 2 {
			t.Fatalf("list by primary key allows two visible links: got %d, %v", len(rows), err)
		}
		if err := db.Upsert(ctx, doc.Name, uuid.New(), map[string]any{"Call": sharedFile}, doc); err != nil {
			t.Fatal(err)
		}
		if !storage.MatchPredicate(map[string]any{"id": sharedFile}, ownID) {
			t.Fatal("reading still permits a link shared by two documents")
		}
		linked.RequireAll = true
		if storage.MatchPredicate(map[string]any{"id": sharedFile}, ownID) {
			t.Fatal("writing requires access to the second linked document as well")
		}
		rows, err = db.List(ctx, call.Name, call, storage.ListParams{RowFilter: ownID, RowFilterEvaluated: true})
		if err != nil || len(rows) != 1 {
			t.Fatalf("list by primary key requires access to all links: got %d, %v", len(rows), err)
		}
	})
}

func TestLinkedDocumentTextKey(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		key := metadata.Field{Name: "Trace", Type: metadata.FieldTypeString}
		call := &metadata.Entity{Name: "TraceCall", Kind: metadata.KindDocument,
			Fields: []metadata.Field{key, {Name: "Scope", Type: metadata.FieldTypeString}},
		}
		queue := &metadata.Entity{Name: "TraceEvent", Kind: metadata.KindCatalog, Fields: []metadata.Field{key}}
		if err := db.Migrate(ctx, []*metadata.Entity{call, queue}); err != nil {
			t.Fatal(err)
		}
		for _, seed := range []struct{ trace, scope string }{
			{"own", "allowed"}, {"own", "allowed"}, {"mixed", "allowed"}, {"mixed", "denied"},
			{"blocked", "denied"}, {"", "allowed"},
		} {
			if err := db.Upsert(ctx, call.Name, uuid.New(), map[string]any{"Trace": seed.trace, "Scope": seed.scope}, call); err != nil {
				t.Fatal(err)
			}
		}
		linked := &storage.LinkedDocument{
			Document: call, RequireAll: true, TextKey: true, Links: []storage.LinkedDocumentPath{{Field: key}},
			Scope: &storage.Predicate{Field: "Scope", Op: "eq", Value: "allowed"},
		}
		linked.MatchText = func(key string) (bool, error) { return db.HasLinkedDocumentText(ctx, linked, key) }
		pred := &storage.Predicate{Field: key.Name, LinkedDocument: linked}
		for _, trace := range []string{"own", "OWN", "mixed", "blocked", "", "unbound"} {
			fields := map[string]any{"Trace": trace}
			if err := db.Upsert(ctx, queue.Name, uuid.New(), fields, queue); err != nil {
				t.Fatal(err)
			}
			if got := storage.MatchPredicate(fields, pred); got != (trace == "own") {
				t.Errorf("text link %q: got %v", trace, got)
			}
		}
		rows, err := db.List(ctx, queue.Name, queue, storage.ListParams{RowFilter: pred, RowFilterEvaluated: true})
		if err != nil || len(rows) != 1 {
			t.Fatalf("expected one scoped trace: got %d, %v", len(rows), err)
		}
	})
}
