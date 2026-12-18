package report

import (
	"testing"

	"github.com/ivantit66/onebase/internal/metadata"
)

func TestSingleCatalogChoiceQuery(t *testing.T) {
	entities := []*metadata.Entity{{Name: "Staff", Kind: metadata.KindCatalog}}
	p := Param{Name: "Worker", Type: "reference:Staff", ChoiceQuery: "ВЫБРАТЬ Ссылка ИЗ Справочник.Staff"}
	r := &Report{Params: []Param{p}}
	if err := ValidateParamChoices(r, entities); err != nil {
		t.Fatal(err)
	}
	r.External = true
	if ValidateParamChoices(r, entities) == nil {
		t.Fatal("external report accepted a choice query")
	}
	r.External = false
	r.Params[0].ChoiceQueryParams = []string{"Unknown"}
	if ValidateParamChoices(r, entities) == nil {
		t.Fatal("unknown source accepted")
	}
	r.Params[0].ChoiceQueryParams = nil
	r.Params[0].Type = "string"
	if ValidateParamChoices(r, entities) == nil {
		t.Fatal("non-catalog parameter accepted")
	}
}
