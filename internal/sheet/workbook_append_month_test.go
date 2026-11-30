package sheet

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestReplaceAppendMonthRequiresExistingDayCoverage(t *testing.T) {
	const name = "Ноябрь2026"
	original := excelize.NewFile()
	defer original.Close()
	if err := original.SetSheetName(original.GetSheetName(0), name); err != nil {
		t.Fatal(err)
	}
	for ref, text := range map[string]string{"C1": "01.11.26", "D1": "06.11.26", "D3": "10"} {
		if err := original.SetCellStr(name, ref, text); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := original.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		first, last string
		reject      bool
	}{
		{"01.11.26", "05.11.26", true},
		{"02.11.26", "06.11.26", true},
		{"01.11.26", "06.11.26", false},
		{"01.11.26", "07.11.26", false},
	} {
		t.Run(test.first+"-"+test.last, func(t *testing.T) {
			doc := NewDocument()
			doc.GetOrCreateCell(0, 2).Text = test.first
			doc.GetOrCreateCell(0, 3).Text = test.last
			doc.GetOrCreateCell(2, 3).Text = "11"
			update := NewWorkbook()
			if err := update.AddAppendMonthSheet(name, doc); err != nil {
				t.Fatal(err)
			}
			data, err := update.ReplaceXLSX(bytes.NewReader(raw.Bytes()))
			if test.reject {
				if err == nil || !strings.Contains(err.Error(), "01.11.26–06.11.26") || data != nil {
					t.Fatalf("incomplete replacement accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			book, err := excelize.OpenReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer book.Close()
			if got, err := book.GetCellValue(name, "D3"); err != nil || got != "11" {
				t.Fatalf("complete replacement D3 = %q, %v", got, err)
			}
		})
	}
}
