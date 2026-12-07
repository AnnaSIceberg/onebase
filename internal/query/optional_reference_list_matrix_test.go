package query_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestOptionalReferenceList(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		ent := &metadata.Entity{Name: "OptionalList", Kind: metadata.KindCatalog,
			Fields: []metadata.Field{{Name: "Name", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{ent}); err != nil {
			t.Fatal(err)
		}
		a, b := uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{a, b, uuid.New()} {
			if err := db.Upsert(ctx, ent.Name, id, map[string]any{"Name": "item"}, ent); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct {
			name string
			list any
			want int
		}{
			{"unset", nil, 3},
			{"empty", []any{}, 3},
			{"single", []any{a.String()}, 1},
			{"multiple", []any{a.String(), b.String()}, 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res, err := query.Compile(`ВЫБРАТЬ КОЛИЧЕСТВО(*) КАК Всего ИЗ Справочник.OptionalList КАК S
					ГДЕ (&Refs ЕСТЬ ПУСТО ИЛИ S.Ссылка В (&Refs))`, query.CompileOpts{
					Dialect: db.Dialect(), Entities: []*metadata.Entity{ent}, Params: map[string]any{"Refs": tc.list},
				})
				if err != nil {
					t.Fatal(err)
				}
				var got int
				if err := db.QueryRow(ctx, res.SQL, res.Args...).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Fatalf("got %d rows, want %d", got, tc.want)
				}
			})
		}
	})
}
