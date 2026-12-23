package sheet

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestCoveredSummary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		old    []string
		reject bool
	}{
		{"absent", nil, false},
		{"expanded", []string{"Март24", "ИТОГО 2024"}, false},
		{"earlier", []string{"февр.24", "март24"}, true},
		{"hole", []string{"март24", "апр.24", "май24"}, true},
		{"duplicate", []string{"март24", "март24"}, true},
		{"later", []string{"янв.25"}, true},
		{"blank", []string{"", " "}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := excelize.NewFile()
			defer f.Close()
			if tc.old != nil {
				if _, err := f.NewSheet("14Итого"); err != nil {
					t.Fatal(err)
				}
				if err := f.SetSheetRow("14Итого", "C1", &tc.old); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := f.WriteToBuffer()
			if err != nil {
				t.Fatal(err)
			}
			d := NewDocument()
			for i, header := range []string{"март.24", "май.24", "Итого 2024"} {
				d.GetOrCreateCell(0, i+2).Text = header
			}
			b := NewWorkbook()
			if err = b.AddCoveredSummary("14Итого", d); err != nil {
				t.Fatal(err)
			}
			result, err := b.ReplaceXLSX(bytes.NewReader(raw.Bytes()))
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "не покрывает период") || len(result) != 0 {
					t.Fatalf("expected rejection, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			plain := NewWorkbook()
			if err = plain.AddSheet("14Итого", d); err != nil {
				t.Fatal(err)
			}
			if _, err = plain.ReplaceXLSX(bytes.NewReader(raw.Bytes())); err != nil {
				t.Fatal(err)
			}
		})
	}
}
