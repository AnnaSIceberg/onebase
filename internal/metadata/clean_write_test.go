package metadata

import "testing"

func TestCleanSingleLineIdentifiers(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  string
	}{
		{" 9033840550          ", "9033840550"},
		{"\u00a0+7 (903)\u200b 384-05-50\r\n\t", "+7 (903)\u200b 384-05-50"},
		{"\ufeff\u200d\u2060\t  ", ""},
		{"ЛПЦ\u202f-01\u200e", "ЛПЦ\u202f-01"},
		{"\u200b1\u00a02\t3\r\n4\u200d5\ufeff", "1\u00a02\t3\r\n4\u200d5"},
		{"  000042\u200c ", "000042"},
	} {
		got := CleanSingleLine(tt.input)
		if got != tt.want || CleanSingleLine(got) != got {
			t.Errorf("CleanSingleLine(%q) = %q, want %q (idempotent)", tt.input, got, tt.want)
		}
	}
}

func TestCleanObjectWriteValuesLeavesNotesAndOmittedFields(t *testing.T) {
	phone := Field{Name: "Телефон", Type: FieldTypeString, CleanInvisible: true}
	doc := Entity{Fields: []Field{phone, {Name: "Примечание", Type: FieldTypeString}},
		TableParts: []TablePart{{Name: "Контакты", Fields: []Field{phone}}}}
	fields := map[string]any{"Примечание": "  строка\n\t", "телефон": " 9\u200b03\t "}
	contacts := []map[string]any{{"Телефон": " 321\u00a0"}, {}}
	doc.CleanObjectWriteValues(fields, map[string][]map[string]any{"Контакты": contacts})
	if fields["телефон"] != "9\u200b03" || fields["Примечание"] != "  строка\n\t" || contacts[0]["Телефон"] != "321" || len(contacts[1]) != 0 {
		t.Fatalf("unexpected values: %#v %#v", fields, contacts)
	}
}
