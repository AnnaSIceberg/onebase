package storage_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestInfoRegTextReferencePredicateSQLAndRowMatch(t *testing.T) {
	testInfoRegTextReferencePredicateSQLAndRowMatch(t, "")
}

func TestInfoRegTypedDocumentKeyPredicateSQLAndRowMatch(t *testing.T) {
	testInfoRegTextReferencePredicateSQLAndRowMatch(t, metadata.KindDocument)
}

func TestInfoRegTypedCatalogKeyPredicateSQLAndRowMatch(t *testing.T) {
	testInfoRegTextReferencePredicateSQLAndRowMatch(t, metadata.KindCatalog)
}

func testInfoRegTextReferencePredicateSQLAndRowMatch(t *testing.T, textKind metadata.Kind) {
	t.Helper()
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := t.Context()
		kind := metadata.KindDocument
		if textKind == metadata.KindCatalog {
			kind = metadata.KindCatalog
		}
		job := &metadata.Entity{Name: "PolicyJob", Kind: kind, Fields: []metadata.Field{
			{Name: "Direction", Type: metadata.FieldTypeString},
		}}
		log := &metadata.InfoRegister{Name: "JobStatusTextKey", Dimensions: []metadata.Field{
			{Name: "Label", Type: metadata.FieldTypeString},
		}, Resources: []metadata.Field{{Name: "JobKey", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{job}); err != nil {
			t.Fatal(err)
		}
		if err := db.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{log}); err != nil {
			t.Fatal(err)
		}
		own, foreign := uuid.New(), uuid.New()
		for id, direction := range map[uuid.UUID]string{own: "mine", foreign: "elsewhere"} {
			if err := db.Upsert(ctx, job.Name, id, map[string]any{"Direction": direction}, job); err != nil {
				t.Fatal(err)
			}
		}
		type referenceCase struct {
			label string
			key   any
			want  bool
		}
		cases := []referenceCase{
			{"canonical", own.String(), true},
			{"upper-and-spaces", " " + strings.ToUpper(own.String()) + " ", true},
			{"neighbor", foreign.String(), false},
			{"dangling", uuid.New().String(), false},
			{"missing", nil, false},
			{"invalid", "not-a-reference", false},
			{"braced", "{" + own.String() + "}", false},
			{"dashless", strings.ReplaceAll(own.String(), "-", ""), false},
			{"tab", "\t" + own.String(), false},
		}
		if textKind != "" {
			prefix, wrongKind := "Документ.", "Справочник."
			if textKind == metadata.KindCatalog {
				prefix, wrongKind = wrongKind, prefix
			}
			prefix += job.Name + ":"
			cases = []referenceCase{
				{"canonical", prefix + own.String(), true},
				{"upper-uuid-and-spaces", " " + prefix + strings.ToUpper(own.String()) + " ", true},
				{"foreign", prefix + foreign.String(), false},
				{"dangling", prefix + uuid.New().String(), false},
				{"wrong-name-same-id", prefix + "Other:" + own.String(), false},
				{"wrong-kind-same-id", wrongKind + job.Name + ":" + own.String(), false},
				{"lowercase-prefix", strings.ToLower(prefix) + own.String(), textKind == metadata.KindCatalog},
				{"missing-prefix", own.String(), false},
				{"missing", nil, false},
				{"malformed", prefix + own.String() + ":1", false},
				{"tab", "\t" + prefix + own.String(), false},
			}
		}
		policy := &storage.Predicate{
			Field: "JobKey", RefEntity: job, TextReference: true, TextReferenceKind: textKind,
			RefPredicate: &storage.Predicate{Field: "Direction", Op: "eq", Value: "mine"},
		}
		resolver := func(_ *metadata.Entity, id uuid.UUID) (map[string]any, bool) {
			row, err := db.GetByID(ctx, job.Name, id, job)
			return row, err == nil
		}
		for _, tc := range cases {
			dims, data := map[string]any{"Label": tc.label}, map[string]any{"JobKey": tc.key}
			if err := db.InfoRegSet(ctx, log, dims, data, nil); err != nil {
				t.Fatal(err)
			}
			if got := storage.MatchPredicateWithRefs(data, policy, resolver); got != tc.want {
				t.Errorf("%s: row predicate = %t, want %t", tc.label, got, tc.want)
			}
		}
		list, err := db.InfoRegList(ctx, log, storage.RegFilter{RowFilter: policy})
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]bool)
		for _, row := range list {
			got[fmt.Sprint(row["Label"])] = true
		}
		where, args, _, err := storage.PredicateSQLQualified(db.Dialect(), storage.InfoRegisterPredicateEntity(log), policy, 1, "r")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.Query(ctx, "SELECT r.label FROM "+metadata.InfoRegTableName(log.Name)+" AS r WHERE "+where, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		qualified := make(map[string]bool)
		for rows.Next() {
			var label string
			if err := rows.Scan(&label); err != nil {
				t.Fatal(err)
			}
			qualified[label] = true
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, tc := range cases {
			if got[tc.label] != tc.want || qualified[tc.label] != tc.want {
				t.Errorf("%s: list=%t, query=%t, want=%t", tc.label, got[tc.label], qualified[tc.label], tc.want)
			}
		}
	})
}
