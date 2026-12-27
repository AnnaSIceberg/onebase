package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/excel"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/sheet"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"
)

func TestReportNumberGrouping(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{float64(-123), "-123"}, {22000, "22\u00a0000"}, {-1234567.25, "-1\u00a0234\u00a0567.25"}, {decimal.RequireFromString("12345.6789"), "12\u00a0345.6789"},
		{"0022000", "0022000"}, {999, "999"}, {true, "Да"}, {nil, ""},
	} {
		for _, got := range []string{reportNumberCell(tc.v), fmtDetailVal(tc.v), fmtMeasure(tc.v, report.Measure{})} {
			if got != tc.want {
				t.Errorf("%v: %q, want %q", tc.v, got, tc.want)
			}
		}
	}
	m := report.Measure{Format: "0.00%"}
	if got := fmtMeasure(220, m); got != "22\u00a0000,00%" || measureCellForExcel(220, m) != got {
		t.Fatal(got)
	}
	if fmtVal(22000) != "22000" {
		t.Fatal("changed key")
	}
}
func TestReportNumberSheets(t *testing.T) {
	doc := sheet.NewDocument()
	for i, mask := range []string{"", "General", "ЧГ=0;ЧДЦ=2", "#,##0.00", "ЧН=0"} {
		c := doc.GetOrCreateCell(0, i)
		c.Value = 22000
		c.Text = "22000"
		c.Format = mask
	}
	code := doc.GetOrCreateCell(1, 0)
	code.Text = "0022000"
	code.Value = code.Text
	book := sheet.NewWorkbook()
	if err := book.AddSheet("Test", doc); err != nil {
		t.Fatal(err)
	}
	book.GroupReportNumbers()
	if doc.GetOrCreateCell(0, 0).DisplayText() != "22000" {
		t.Fatal("changed source")
	}
	copyDoc := book.Sheets()[0].Document
	for i, want := range []string{"22\u00a0000", "22\u00a0000", "22\u00a0000,00", "22\u00a0000.00", "22\u00a0000"} {
		c := copyDoc.GetOrCreateCell(0, i)
		if c.DisplayText() != want || !strings.HasPrefix(c.ExcelFormat(), "#,##0") {
			t.Errorf("%d: %q %q", i, c.DisplayText(), c.ExcelFormat())
		}
	}
	if !strings.Contains(copyDoc.HTMLString(), "22\u00a0000") || copyDoc.GetOrCreateCell(1, 0).DisplayText() != code.Text {
		t.Fatal("HTML")
	}
	check := func(raw []byte, err error) {
		if err != nil {
			t.Fatal(err)
		}
		f, err := excelize.OpenReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		name := f.GetSheetName(0)
		for _, ref := range []string{"A1", "A2"} {
			v, err := f.GetCellValue(name, ref, excelize.Options{RawCellValue: true})
			if err == nil && v == "22000" {
				id, err := f.GetCellStyle(name, ref)
				if err != nil {
					t.Fatal(err)
				}
				st, err := f.GetStyle(id)
				if err != nil || st.CustomNumFmt == nil || *st.CustomNumFmt != "#,##0" {
					t.Fatalf("style %+v %v", st, err)
				}
				return
			}
		}
		t.Fatal("numeric cell missing")
	}
	check(book.XLSX())
	check(excel.ExportListWithRowStyles([]string{"val"}, [][]any{{22000}}, nil, reportExportStats{}.excelPresentation(1)))
}
