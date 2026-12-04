package sheet

import (
	"bytes"
	"slices"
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

func TestReplaceAppendMonthRejectsEarlierMonthBeforeReplacingYear(t *testing.T) {
	original := excelize.NewFile()
	defer original.Close()
	const october, november, totals = "Октябрь2026", "Ноябрь2026", "Итого"
	if err := original.SetSheetName(original.GetSheetName(0), october); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{november, totals} {
		if _, err := original.NewSheet(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, cell := range []struct{ name, ref, text string }{
		{october, "C1", "31.10.26"},
		{november, "C1", "25.11.26"},
		{totals, "C1", "окт.26"},
		{totals, "D1", "нояб.26"},
		{totals, "E1", "Итого 2026"},
		{totals, "A3", "Формы"},
		{totals, "C3", "16"},
		{totals, "D3", "10"},
		{totals, "E3", "26"},
	} {
		if err := original.SetCellStr(cell.name, cell.ref, cell.text); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := original.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	month := NewDocument()
	month.GetOrCreateCell(0, 2).Text = "31.10.26"
	summary := NewDocument()
	summary.GetOrCreateCell(0, 2).Text = "окт.26"
	summary.GetOrCreateCell(2, 0).Text = "Формы"
	summary.GetOrCreateCell(2, 2).Text = "17"
	update := NewWorkbook()
	if err := update.AddPeriodSummary(totals, summary, PeriodSummary{
		Period: "окт.26", Total: "Итого 2026", Rows: []PeriodSummaryRow{{Row: 3}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := update.AddAppendMonthSheet(october, month); err != nil {
		t.Fatal(err)
	}
	data, err := update.ReplaceXLSX(bytes.NewReader(raw.Bytes()))
	if err == nil || data != nil || !strings.Contains(err.Error(), "более поздний месяц 11.2026") {
		t.Fatalf("prior month accepted: %v", err)
	}
}

func TestReplaceAppendMonthPlacesNewAndMisplacedTabsAfterPreviousMonth(t *testing.T) {
	for _, misplaced := range []bool{false, true} {
		book := excelize.NewFile()
		previous := book.GetSheetName(0)
		if err := book.SetCellStr(previous, "C1", "30.11.26"); err != nil {
			t.Fatal(err)
		}
		summary, err := book.NewSheet("Итого")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := book.NewSheet("Лист1"); err != nil {
			t.Fatal(err)
		}
		if misplaced {
			if _, err := book.NewSheet("Декабрь2026"); err != nil {
				t.Fatal(err)
			}
			if err := book.SetCellStr("Декабрь2026", "C1", "01.12.26"); err != nil {
				t.Fatal(err)
			}
		}
		book.SetActiveSheet(summary)
		if err := book.SetDefinedName(&excelize.DefinedName{Name: "SummaryValue", Scope: "Итого", RefersTo: "'Итого'!$A$1"}); err != nil {
			t.Fatal(err)
		}
		raw, err := book.WriteToBuffer()
		if err != nil {
			t.Fatal(err)
		}
		if err := book.Close(); err != nil {
			t.Fatal(err)
		}

		month := NewDocument()
		month.GetOrCreateCell(0, 2).Text = "01.12.26"
		update := NewWorkbook()
		if err := update.AddAppendMonthSheet("Декабрь2026", month); err != nil {
			t.Fatal(err)
		}
		out, err := update.ReplaceXLSX(bytes.NewReader(raw.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		result, err := excelize.OpenReader(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if got, want := result.GetSheetList(), []string{previous, "Декабрь2026", "Итого", "Лист1"}; !slices.Equal(got, want) {
			t.Errorf("misplaced=%t sheets %v, want %v", misplaced, got, want)
		}
		if got := result.GetSheetName(result.GetActiveSheetIndex()); got != "Итого" {
			t.Errorf("misplaced=%t active sheet %q, want Итого", misplaced, got)
		}
		if !slices.ContainsFunc(result.GetDefinedName(), func(entry excelize.DefinedName) bool {
			return entry.Name == "SummaryValue" && entry.Scope == "Итого"
		}) {
			t.Errorf("misplaced=%t lost scope of the summary's local name", misplaced)
		}
		if err := result.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
