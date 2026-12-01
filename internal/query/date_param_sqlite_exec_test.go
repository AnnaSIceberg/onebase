package query_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

// Регресс на issue #462: дата документа и параметр запроса должны сравниваться
// как одинаково сериализованные UTC-моменты даже при не-UTC зоне процесса.
func TestSQLiteDateFieldComparisonWithTimeParam(t *testing.T) {
	ctx := context.Background()
	db, err := storage.ConnectSQLite(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec(ctx, `
		CREATE TABLE закрытиемесяца (
			номер TEXT,
			месяц TEXT
		)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx,
		"INSERT INTO закрытиемесяца(номер, месяц) VALUES(?, ?)",
		"0001", "2026-06-30T20:59:00Z",
	); err != nil {
		t.Fatal(err)
	}

	moscow := time.FixedZone("Europe/Moscow", 3*60*60)
	boundary := time.Date(2026, 7, 1, 0, 0, 0, 0, moscow) // 2026-06-30T21:00:00Z
	entity := &metadata.Entity{
		Name: "ЗакрытиеМесяца",
		Kind: metadata.KindDocument,
		Fields: []metadata.Field{
			{Name: "Номер", Type: metadata.FieldTypeString},
			{Name: "Месяц", Type: metadata.FieldTypeDate},
		},
	}
	result, err := query.Compile(
		`ВЫБРАТЬ Номер ИЗ Документ.ЗакрытиеМесяца ГДЕ Месяц < &Граница`,
		query.CompileOpts{
			Dialect:  db.Dialect(),
			Entities: []*metadata.Entity{entity},
			Params:   map[string]any{"Граница": boundary},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Args) != 1 || result.Args[0] != "2026-06-30T21:00:00Z" {
		t.Fatalf("параметр даты = %v, want RFC3339 UTC", result.Args)
	}

	var number string
	if err := db.QueryRow(ctx, result.SQL, result.Args...).Scan(&number); err != nil {
		t.Fatalf("запрос не вернул документ 20:59Z перед границей 21:00Z: %v", err)
	}
	if number != "0001" {
		t.Fatalf("номер = %q, want 0001", number)
	}
}

func TestSQLiteDateComparisonFromJoinedDocument(t *testing.T) {
	ctx := context.Background()
	db, err := storage.ConnectSQLite(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `
		CREATE TABLE marker (link TEXT);
		CREATE TABLE enrollment (id TEXT, created TEXT);
		INSERT INTO enrollment VALUES ('old','2026-06-30T20:59:00Z'), ('eligible','2026-06-30T21:00:00Z');
		INSERT INTO marker VALUES ('old'), ('eligible');
	`); err != nil {
		t.Fatal(err)
	}
	entities := []*metadata.Entity{
		{Name: "Marker", Kind: metadata.KindCatalog, Fields: []metadata.Field{{Name: "Link", Type: metadata.FieldTypeString}}},
		{Name: "Enrollment", Kind: metadata.KindDocument, Fields: []metadata.Field{{Name: "Created", Type: metadata.FieldTypeDate}}},
	}
	boundary := time.Date(2026, 7, 1, 0, 0, 0, 0, time.FixedZone("MSK", 3*60*60))
	result, err := query.Compile(`ВЫБРАТЬ М.Link ИЗ Справочник.Marker КАК М
		ВНУТРЕННЕЕ СОЕДИНЕНИЕ Документ.Enrollment КАК Д ПО Д.Ссылка = М.Link
		ГДЕ Д.Created >= &Граница`, query.CompileOpts{
		Dialect: db.Dialect(), Entities: entities, Params: map[string]any{"Граница": boundary},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, _, err := query.Run(ctx, db, &result)
	if err != nil || len(rows) != 1 || rows[0]["link"] != "eligible" {
		t.Fatalf("got %v, %v; want eligible only (%s, %v)", rows, err, result.SQL, result.Args)
	}
}
