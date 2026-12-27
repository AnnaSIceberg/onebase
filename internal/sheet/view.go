package sheet

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ivantit66/onebase/internal/format1c"
	"github.com/shopspring/decimal"
)

// Reference is an inert typed drilldown, never an arbitrary URL or command.
type Reference struct{ Entity, ID string }
type RowGroup struct {
	Closed                       bool
	Start, HeaderEnd, End, Level int
	Title                        string
	Expanded                     bool
}

func (d *Document) ResolvedGroups() []RowGroup {
	maxRow, _ := d.ContentBounds()
	groups := append([]RowGroup(nil), d.Groups...)
	for i := range groups {
		if !groups[i].Closed {
			groups[i].End = maxRow
		}
		for j := i + 1; j < len(groups); j++ {
			if groups[j].Level <= groups[i].Level && groups[j].Start <= groups[i].End {
				groups[i].End = groups[j].Start - 1
				break
			}
		}
	}
	return groups
}

// Snapshot detaches mutable builder cells, dimensions and areas from the viewer.
func (d *Document) Snapshot() *Document {
	out := *d
	out.Cells = make(map[CellKey]*Cell, len(d.Cells))
	for k, c := range d.Cells {
		if c != nil {
			v := *c
			v.DrilldownPayload = c.DrilldownPayload.Clone()
			if c.Drilldown != nil {
				r := *c.Drilldown
				v.Drilldown = &r
			}
			out.Cells[k] = &v
		}
	}
	out.ColWidths = make(map[int]float64, len(d.ColWidths))
	for k, v := range d.ColWidths {
		out.ColWidths[k] = v
	}
	out.RowHeights = make(map[int]float64, len(d.RowHeights))
	for k, v := range d.RowHeights {
		out.RowHeights[k] = v
	}
	out.Groups = append([]RowGroup(nil), d.Groups...)
	out.PageBreaks = append([]int(nil), d.PageBreaks...)
	if d.HeaderArea != nil {
		a := *d.HeaderArea
		a.Cells = make(map[string]*Cell, len(d.HeaderArea.Cells))
		for k, c := range d.HeaderArea.Cells {
			if c != nil {
				v := *c
				v.DrilldownPayload = c.DrilldownPayload.Clone()
				if c.Drilldown != nil {
					ref := *c.Drilldown
					v.Drilldown = &ref
				}
				a.Cells[k] = &v
			}
		}
		out.HeaderArea = &a
	}
	return &out
}

// DisplayText preserves numeric Value for export; formatting only affects text.
// The supported 1C subset is ЧДЦ, ЧГ, ЧН and conventional Excel decimal/% masks.
type numberStyle struct {
	digits, minimum          int
	group, percent           bool
	percentSuffix            bool
	decimal, separator, zero string
	hasZero                  bool
	// oneC — формат 1С (ЧДЦ/ЧГ/ЧН…), как Формат() модуля: без ЧДЦ число
	// выводится со своими знаками, ноль без ЧН — пусто.
	oneC bool
}

func parseNumberStyle(format string) numberStyle {
	st := numberStyle{decimal: ".", separator: ","}
	if strings.Contains(format, "Ч") {
		options := map[string]string{}
		for _, part := range strings.Split(format, ";") {
			key, value, ok := strings.Cut(part, "=")
			if ok {
				options[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), "'\"")
			}
		}
		st.oneC = true
		st.digits = -1 // без ЧДЦ — знаки самого значения, как Формат(1, "ЧН=0") = «1»
		st.minimum = 0
		st.decimal = ","
		st.separator = " "
		st.group = options["ЧГ"] != "0"
		if v, ok := options["ЧДЦ"]; ok {
			st.digits, _ = strconv.Atoi(v)
			st.minimum = st.digits
		}
		if v, ok := options["ЧРД"]; ok {
			st.decimal = v
		}
		if v, ok := options["ЧРГ"]; ok {
			st.separator = v
		}
		st.zero, st.hasZero = options["ЧН"]
	} else {
		st.group = strings.Contains(format, "#,##")
		st.percentSuffix = strings.Contains(format, "%")
		multiplierMask := strings.NewReplacer("\"%\"", "", "\\%", "").Replace(format)
		st.percent = strings.Contains(multiplierMask, "%")
		if dot := strings.IndexByte(format, '.'); dot >= 0 {
			for _, r := range format[dot+1:] {
				if r == '0' || r == '#' {
					st.digits++
					if r == '0' {
						st.minimum++
					}
				} else {
					break
				}
			}
		}
	}
	return st
}

// GroupReportNumbers is applied to completed report output, never to source
// layouts, document printing, formulas or drilldown data.
func (d *Document) GroupReportNumbers() {
	mark := func(c *Cell) {
		if c != nil {
			c.reportNumber = format1c.ReportNumber(c.Value)
		}
	}
	for _, c := range d.Cells {
		mark(c)
	}
	if d.HeaderArea != nil {
		for _, c := range d.HeaderArea.Cells {
			mark(c)
		}
	}
}

func (b *Workbook) GroupReportNumbers() {
	for _, sh := range b.sheets {
		sh.doc.GroupReportNumbers()
	}
}

func (c *Cell) DisplayText() string {
	text := c.displayText()
	if c.reportNumber {
		if (c.Format == "" || c.Format == "General") && text == fmt.Sprint(c.Value) {
			text = format1c.ReportDecimal(c.Value)
		}
		return format1c.GroupReportDigits(text)
	}
	return text
}

func (c *Cell) displayText() string {
	if value, ok := c.Value.(bool); ok {
		return format1c.Bool(value)
	}
	if c.Format == "" || c.Format == "General" {
		return c.Text
	}
	// Дата с форматом ДЛФ/ДФ — в местном времени приложения: драйвер SQLite
	// отдаёт момент в UTC, и 10.09 00:00 МСК выводилось бы 09.09.
	if t, ok := c.Value.(time.Time); ok {
		if text, ok := format1c.Date(t.In(time.Local), c.Format); ok {
			return text
		}
	}
	value, err := decimal.NewFromString(fmt.Sprint(c.Value))
	if err != nil {
		return c.Text
	}
	st := parseNumberStyle(c.Format)
	if (st.digits < 0 && !st.oneC) || st.digits > 15 {
		return c.Text
	}
	if value.IsZero() && (st.hasZero || st.oneC) {
		return st.zero // формат 1С без ЧН: ноль пуст, как Формат(0, "ЧДЦ=2")
	}
	if st.percent {
		value = value.Mul(decimal.NewFromInt(100))
	}
	text := value.String()
	if st.digits >= 0 {
		text = value.StringFixed(int32(st.digits))
	}
	integral, fraction, _ := strings.Cut(text, ".")
	for len(fraction) > st.minimum && strings.HasSuffix(fraction, "0") {
		fraction = strings.TrimSuffix(fraction, "0")
	}
	if st.group && !c.reportNumber {
		sign := ""
		if strings.HasPrefix(integral, "-") {
			sign = "-"
			integral = integral[1:]
		}
		var parts []string
		for len(integral) > 3 {
			parts = append([]string{integral[len(integral)-3:]}, parts...)
			integral = integral[:len(integral)-3]
		}
		parts = append([]string{integral}, parts...)
		integral = sign + strings.Join(parts, st.separator)
	}
	text = integral
	if fraction != "" {
		text += st.decimal + fraction
	}
	if st.percentSuffix {
		text += "%"
	}
	return text
}

func (c *Cell) ExcelFormat() string {
	if c.reportNumber {
		if c.Format == "" || c.Format == "General" {
			return format1c.ReportExcelMask(c.Value)
		}
		if c.Format == "0" || strings.HasPrefix(c.Format, "0.") || c.Format == "0%" {
			return "#,##" + c.Format
		}
	}
	// Формат даты 1С (ДЛФ/ДФ) Excel не понимает — переводим в его маску.
	if mask, ok := excelDateMask(c.Format); ok {
		return mask
	}
	if !strings.Contains(c.Format, "Ч") {
		return c.Format
	}
	st := parseNumberStyle(c.Format)
	if st.digits > 15 {
		return "General"
	}
	if c.reportNumber && st.digits < 0 {
		f := format1c.ReportExcelMask(c.Value)
		zero := ""
		if st.hasZero {
			zero = `"` + strings.ReplaceAll(st.zero, `"`, `""`) + `"`
		}
		return f + ";-" + f + ";" + zero
	}
	if st.digits < 0 {
		// Знаки самого значения; ноль без ЧН — пустая секция, как на экране.
		if st.hasZero {
			return "General;-General;\"" + strings.ReplaceAll(st.zero, "\"", "\"\"") + "\""
		}
		return "General;-General;"
	}
	f := "0"
	if st.group || c.reportNumber {
		f = "#,##0"
	}
	if st.digits > 0 {
		f += "." + strings.Repeat("0", st.digits)
	}
	if st.hasZero {
		f += ";-" + f + ";\"" + strings.ReplaceAll(st.zero, "\"", "\"\"") + "\""
	} else {
		f += ";-" + f + ";" // ноль без ЧН — пусто, как на экране
	}
	return f
}

// excelDateMask переводит формат даты 1С ячейки в маску Excel: ДЛФ D/DT/T/DD
// (и Д/ДВ/В/ДД) и шаблон ДФ. Второе значение false — формат не датный.
func excelDateMask(format string) (string, bool) {
	upper := strings.ToUpper(format)
	if i := strings.Index(upper, "ДЛФ="); i >= 0 || strings.Contains(upper, "DLF=") {
		if i < 0 {
			i = strings.Index(upper, "DLF=")
		}
		mode := strings.Trim(strings.TrimSpace(strings.SplitN(string([]rune(upper)[len([]rune(upper[:i]))+4:]), ";", 2)[0]), "'\"")
		switch mode {
		case "D", "Д":
			return "dd.mm.yyyy", true
		case "T", "В":
			return "h:mm:ss", true
		case "DT", "ДВ":
			return "dd.mm.yyyy h:mm:ss", true
		case "DD", "ДД":
			return "d mmmm yyyy", true
		case "DDT", "ДДВ":
			return "d mmmm yyyy h:mm:ss", true
		}
		return "", false
	}
	lower := strings.ToLower(format)
	if !strings.Contains(lower, "дф=") && !strings.Contains(lower, "df=") {
		return "", false
	}
	pattern := ""
	for _, key := range []string{"ДФ=", "дф=", "DF=", "df="} {
		if i := strings.Index(format, key); i >= 0 {
			pattern = strings.Trim(strings.TrimSpace(strings.SplitN(format[i+len(key):], ";", 2)[0]), "'")
			break
		}
	}
	if pattern == "" {
		return "", false
	}
	return strings.NewReplacer(
		"гггг", "yyyy", "гг", "yy",
		"ММММ", "mmmm", "MMMM", "mmmm", "МММ", "mmm", "MMM", "mmm", "ММ", "mm", "MM", "mm",
		"дд", "dd", "д", "d",
		"ЧЧ", "hh", "HH", "hh", "Ч", "h", "H", "h",
		"мм", "mm", "сс", "ss",
	).Replace(pattern), true
}
