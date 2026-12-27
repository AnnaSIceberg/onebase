package metadata

import "testing"

func TestPersonalFilterChoiceFields(t *testing.T) {
	e := &Entity{Name: "Branch", Kind: KindCatalog, Fields: []Field{{Name: "Visible", Type: FieldTypeBool}, {Name: "Title", Type: FieldTypeString}}}
	for _, name := range []string{"Visible", "Missing", "Title"} {
		e.PersonalFilterChoices = map[string]bool{name: true}
		if err := Validate([]*Entity{e}, nil); (err == nil) != (name == "Visible") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
