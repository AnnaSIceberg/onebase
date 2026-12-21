package ui

import (
	"github.com/ivantit66/onebase/internal/metadata"
	"testing"
)

func TestDocumentRelatedListColumn(t *testing.T) {
	e := &metadata.Entity{Kind: metadata.KindDocument, Fields: []metadata.Field{{Name: "Реклама", RefEntity: "Канал"}, {Name: "Дата"}}}
	f := relatedListColumn(e, "Список.Реклама.БрендКомпании")
	if f == nil || f.Name != "Реклама.БрендКомпании" || f.RefEntity != "" {
		t.Fatal(f)
	}
	for _, path := range []string{"Список.Дата.Год", "Реклама.БрендКомпании", "Список.Реклама.", "Список.Реклама.А.Б", "Список.Нет.Б"} {
		if relatedListColumn(e, path) != nil {
			t.Fatal(path)
		}
	}
	for _, fields := range [][]metadata.Field{{*f}, {*f, e.Fields[0]}, {e.Fields[0], *f}} {
		got := listProjection(e, fields)
		if len(got) != 1 || got[0].Name != "Реклама" {
			t.Fatal(got)
		}
	}
}
