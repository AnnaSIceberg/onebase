package sheet

import (
	"strings"
	"testing"
)

func TestHTMLReportBordersUseCellColor(t *testing.T) {
	d := NewDocument()
	d.SetCell(0, 0, "")
	*d.GetCell(0, 0) = Cell{
		Border: "thin", BorderColor: "#ccc085",
		BorderTop: "thin", BorderBottom: "thin", BorderLeft: "thin", BorderRight: "none",
	}
	d.SetCell(0, 1, "Сумма")
	*d.GetCell(0, 1) = Cell{Text: "Сумма", Border: "thick", BorderColor: "#000"}
	d.SetCell(0, 2, "Таблица")
	*d.GetCell(0, 2) = Cell{Text: "Таблица", Border: "thin", BorderColor: "#ccc085"}
	legacy := d.HTMLString()
	if strings.Contains(legacy, "#ccc085") {
		t.Fatal("цвет оформления отчёта попал в прежнее представление")
	}
	html := d.HTML(HTMLOptions{CellTextFlow: true})
	for _, expected := range []string{
		"border-left:1px solid #ccc085;border-top:1px solid #ccc085;border-right:none;border-bottom:1px solid #ccc085",
		"border:2px solid #000",
		"border:1px solid #ccc085",
	} {
		if !strings.Contains(html, expected) {
			t.Errorf("missing %q", expected)
		}
	}
}
