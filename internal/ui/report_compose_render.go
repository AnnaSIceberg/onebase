package ui

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ivantit66/onebase/internal/csssafe"
	"github.com/ivantit66/onebase/internal/format1c"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/compose"
	"github.com/ivantit66/onebase/internal/sheet"
	"github.com/ivantit66/onebase/internal/widget"
)

// renderComposedTable строит единую <table> с раскрываемыми группами,
// итогами в строках групп, общим итогом и условным оформлением деталей. Порядок строк задаёт
// walkComposed (общий с Excel-выгрузкой); htmlComposeSink рисует каждую строку.
func renderComposedTable(res *compose.Result, spec *report.Composition, drilldowns ...*reportDrilldownRenderer) template.HTML {
	return renderComposedTablePresented(res, spec, reportCompositionPresentation{}, drilldowns...)
}

func renderComposedTablePresented(res *compose.Result, spec *report.Composition, presentation reportCompositionPresentation, drilldowns ...*reportDrilldownRenderer) template.HTML {
	var b strings.Builder
	var links *reportDrilldownRenderer
	if len(drilldowns) > 0 {
		links = drilldowns[0]
	}
	depth, collapsed := collapseLevel(spec)
	b.WriteString(`<table class="` + appearanceClass(spec) + `"`)
	if collapsed {
		fmt.Fprintf(&b, ` data-collapse-to="%d"`, depth)
	}
	b.WriteString(`>`)
	b.WriteString(`<thead><tr>`)
	if composedLabelColumn(spec) {
		b.WriteString(`<th>` + html.EscapeString(presentation.groupHeader(spec)) + `</th>`)
	}
	for _, d := range spec.DetailFields {
		b.WriteString(`<th class="detail-field">` + html.EscapeString(detailFieldTitle(d)) + `</th>`)
	}
	for _, m := range spec.Measures {
		b.WriteString(`<th class="num" style="` + html.EscapeString(measureAlign(m)) + `">` + html.EscapeString(presentation.measureTitle(m)) + `</th>`)
	}
	if links.HasRows() {
		b.WriteString(`<th>` + html.EscapeString(links.RowTitle()) + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody>`)
	sink := &htmlComposeSink{b: &b, spec: spec, collapseTo: depth, drilldowns: links, presentation: presentation}
	if !collapsed {
		sink.collapseTo = -1
	}
	walkComposed(res, spec, sink)
	b.WriteString(`</tbody></table>`)
	return template.HTML(b.String()) //nolint:gosec // G203: HTML собран с html.EscapeString на каждом значении
}

// Flat details need no group/indent column. An explicitly configured drilldown
// still needs its own cell, and grouped/aggregate-only layouts keep their labels.
func composedLabelColumn(spec *report.Composition) bool {
	return spec.GroupRowNumber || len(spec.Groupings) > 0 || !spec.Detail || (spec.DetailLink != "" && spec.DetailEntity != "")
}

// collapseLevel читает начальное состояние групп из компоновки (issue #575):
// уровни 0..N развёрнуты, глубже — свёрнуто. Второе значение false — ключа нет,
// отчёт открывается полностью развёрнутым, как было всегда. Отрицательное
// значение равнозначно нулю: «свернуть всё, что можно».
func collapseLevel(spec *report.Composition) (int, bool) {
	if spec == nil || spec.Appearance.CollapseTo == nil {
		return 0, false
	}
	if n := *spec.Appearance.CollapseTo; n > 0 {
		return n, true
	}
	return 0, true
}

// htmlComposeSink рисует строки скомпонованного отчёта в HTML-таблицу.
//
// collapseTo — уровень начального сворачивания (-1 = не сворачивать). Строку
// глубже этого уровня рисуем скрытой, а группу на нём и глубже — с маркером
// «▶»: раскрытие идёт по одному уровню за клик, иначе первый же клик по
// свёрнутой группе снова вываливал всё поддерево.
type htmlComposeSink struct {
	b            *strings.Builder
	spec         *report.Composition
	collapseTo   int
	drilldowns   *reportDrilldownRenderer
	presentation reportCompositionPresentation
}

// hiddenStyle возвращает display:none для строк, скрытых начальным
// сворачиванием. Детали группы уровня L приходят с level = L+1.
func (h *htmlComposeSink) hiddenStyle(level int) string {
	if h.collapseTo >= 0 && level > h.collapseTo {
		return "display:none"
	}
	return ""
}

// measureCells выводит ячейки показателей строки: выравнивание + условное
// оформление по styles[поле]. Общий код для строк группы, подытога и детали
// (раньше один и тот же цикл был скопирован трижды).
func (h *htmlComposeSink) measureCells(vals map[string]any, styles map[string]report.CellStyle) {
	h.detailFieldCells(nil)
	h.measureOnlyCells(vals, styles, nil)
}

// detailFieldCells — ячейки полей детальной записи. Строки групп и итогов
// передают nil: колонки есть, значений в них нет.
func (h *htmlComposeSink) detailFieldCells(detail *compose.DetailRow) {
	for _, d := range h.spec.DetailFields {
		style, text := "", ""
		if detail != nil {
			style = cssOf(detail.Styles[d.Field])
			text = string(h.drilldowns.Cell(d.Field, detail.Values, fmtDetailValInLocation(detailFieldValue(h.spec, detail, d.Field), h.presentation.location())))
		}
		h.b.WriteString(`<td class="detail-field" style="` + html.EscapeString(style) + `">` + text + `</td>`)
	}
}

func (h *htmlComposeSink) measureOnlyCells(vals map[string]any, styles map[string]report.CellStyle, detail *compose.DetailRow) {
	for _, m := range h.spec.Measures {
		cell := joinStyles(measureAlign(m), cssOf(styles[m.Field]))
		text := html.EscapeString(fmtMeasure(vals[m.Field], m))
		if detail != nil {
			text = string(h.drilldowns.Cell(m.Field, detail.Values, fmtMeasure(detailMeasureValue(detail, m.Field), m)))
		}
		h.b.WriteString(`<td class="num" style="` + html.EscapeString(cell) + `">` + text + `</td>`)
	}
}

const reportGroupFoldSpacer = `<span class="rc-fold-spacer" aria-hidden="true"></span>`

func (h *htmlComposeSink) group(g *compose.Group, level int, path string) {
	pad := fmt.Sprintf("padding-left:%dpx", 8+level*18)
	fill, darkFill := composedGroupFill(level, len(h.spec.Groupings)), composedGroupDarkFill(level, len(h.spec.Groupings))
	if explicit := csssafe.Color(g.Styles[""].Background); explicit != "" {
		fill, darkFill = explicit, explicit
	}
	rowStyle := joinStyles(cssOf(g.Styles[""]), h.hiddenStyle(level))
	if fill != "" {
		rowStyle = joinStyles(rowStyle, "--rc-group-fill:"+fill+";--rc-group-dark:"+darkFill)
	}
	marker := reportGroupFoldSpacer
	if len(g.Children) > 0 || (h.spec.Detail && len(g.Details) > 0) {
		open := h.collapseTo < 0 || level < h.collapseTo
		text := "+"
		if open {
			text = "−"
		}
		marker = fmt.Sprintf(`<button type="button" class="rc-fold" aria-expanded="%t" aria-label="%s">%s</button>`, open, html.EscapeString(h.presentation.groupLabel(g.Field, g.Key)), text)
	}
	label := h.presentation.groupLabel(g.Field, g.Key)
	renderedLabel := html.EscapeString(label)
	if g.ReferenceID != "" {
		renderedLabel = string(h.drilldowns.Cell(g.Field, map[string]any{g.Field: g.ReferenceID}, label))
	}
	fmt.Fprintf(h.b, `<tr class="grp" data-group="%s" data-level="%d" style="%s"><td style="%s">%s%s</td>`,
		html.EscapeString(path), level, html.EscapeString(rowStyle), pad, marker, renderedLabel)
	h.measureCells(g.Subtotals, g.Styles)
	if h.drilldowns.HasRows() {
		h.b.WriteString(`<td></td>`)
	}
	h.b.WriteString(`</tr>`)
}

func (h *htmlComposeSink) detail(d compose.DetailRow, level int, path string, ordinal int) {
	rowStyle := joinStyles(cssOf(d.Styles[""]), h.hiddenStyle(level))
	fmt.Fprintf(h.b, `<tr class="det" data-parent="%s" style="%s">`, html.EscapeString(path), html.EscapeString(rowStyle))
	// Первая ячейка: ссылка-расшифровка на исходный документ (если настроено).
	// Ссылка строится только когда заданы DetailLink, DetailEntity и значение поля
	// непустое. Без DetailEntity переход бессмыслен — выводим пустую ячейку.
	if composedLabelColumn(h.spec) {
		number := ""
		if h.spec.GroupRowNumber {
			number = strconv.Itoa(ordinal)
		}
		linked := false
		if h.spec.DetailLink != "" && h.spec.DetailEntity != "" {
			if v := fmtVal(d.Values[h.spec.DetailLink]); v != "" {
				href := "/ui/document/" + url.PathEscape(h.spec.DetailEntity) + "/" + url.PathEscape(v)
				fmt.Fprintf(h.b, `<td style="padding-left:%dpx">%s</td>`, 8+level*18, reportReferenceLink(href, number+"→", h.drilldowns != nil && h.drilldowns.doubleClick))
				linked = true
			}
		}
		if !linked {
			fmt.Fprintf(h.b, `<td style="padding-left:%dpx">%s</td>`, 8+level*18, number)
		}
	}
	h.detailFieldCells(&d)
	h.measureOnlyCells(d.Values, d.Styles, &d)
	if h.drilldowns.HasRows() {
		h.b.WriteString(`<td>` + string(h.drilldowns.Row(d.Values)) + `</td>`)
	}
	h.b.WriteString(`</tr>`)
}

func (h *htmlComposeSink) grand(grand map[string]any) {
	// У общего итога нет условного оформления — measureCells с nil-стилями даёт
	// те же ячейки (только выравнивание), что и прежний отдельный код.
	h.b.WriteString(`<tr class="grand">`)
	if composedLabelColumn(h.spec) {
		h.b.WriteString(`<td>` + html.EscapeString(h.presentation.grandTitle()) + `</td>`)
	}
	h.measureCells(grand, nil)
	if h.drilldowns.HasRows() {
		h.b.WriteString(`<td></td>`)
	}
	h.b.WriteString(`</tr>`)
}

func cssOf(s report.CellStyle) string {
	color := s.Color
	if csssafe.Color(color) == "" {
		color = reportBackgroundForeground(s.Background)
	}
	return cssStyle(color, s.Background, s.Bold, s.Italic)
}

// An explicit opaque background keeps the same foreground in either theme.
// Pick the higher-contrast black/white text only when Color was not supplied.
// Shared form/journal cssStyle semantics are deliberately unchanged.
func reportBackgroundForeground(background string) string {
	rgb := sheet.ColorRGB(background)
	if rgb == "" {
		return ""
	}
	value, err := strconv.ParseUint(rgb, 16, 24)
	if err != nil {
		return ""
	}
	linear := func(channel uint64) float64 {
		c := float64(channel) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	luminance := 0.2126*linear((value>>16)&255) + 0.7152*linear((value>>8)&255) + 0.0722*linear(value&255)
	if (luminance+0.05)/0.05 >= 1.05/(luminance+0.05) {
		return "#000"
	}
	return "#fff"
}

func cssStyle(color, background string, bold, italic bool) string {
	var p []string
	if c := csssafe.Color(color); c != "" {
		p = append(p, "color:"+c)
	}
	if c := csssafe.Color(background); c != "" {
		p = append(p, "background:"+c)
	}
	if bold {
		p = append(p, "font-weight:bold")
	}
	if italic {
		p = append(p, "font-style:italic")
	}
	return strings.Join(p, ";")
}

// measureAlign возвращает CSS-свойство выравнивания для ячейки показателя.
// По умолчанию (пустое Align) — вправо, как было исторически.
func measureAlign(m report.Measure) string {
	switch m.Align {
	case "left", "center":
		return "text-align:" + m.Align
	default:
		return "text-align:right"
	}
}

// appearanceClass возвращает CSS-классы таблицы отчёта по оформлению компоновки
// (план 71). База — "report-composed"; доп. классы выбираются switch'ем по
// фиксированным именам, поэтому недоверенное значение Appearance.Lines (приходит
// и из __settings) не попадает в разметку произвольной строкой. По умолчанию
// выводится полная сетка; явная настройка horizontal оставляет границы строк.
func appearanceClass(spec *report.Composition) string {
	cls := "report-composed"
	if spec == nil {
		return cls
	}
	switch spec.Appearance.Lines {
	case "vertical":
		cls += " rep-lines-v"
	case "horizontal":
	case "none":
		cls += " rep-lines-none"
	default:
		cls += " rep-lines-both"
	}
	if spec.Appearance.Zebra {
		cls += " rep-zebra"
	}
	return cls
}

// joinStyles объединяет два CSS-стиля через ";", пропуская пустые части.
func joinStyles(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + ";" + b
}

// buildComposedChart строит ECharts-option через общий widget.EChartsOption —
// единый вид с виджетами дашборда и предпросмотром (grid, сглаживание линий,
// radius круговой). Ось категорий задаёт Chart.Category: если оно пустое или
// совпадает с верхней группировкой — берём ключи верхнего уровня (как раньше);
// иначе сворачиваем плоские строки rows отдельным проходом по полю Category
// (раньше Category игнорировался и ось всегда шла по группировке).
func buildComposedChart(res *compose.Result, c *report.ChartSpec, rows []compose.Row, spec report.Composition, ev compose.Evaluator, presentation reportCompositionPresentation) map[string]any {
	if c == nil {
		return nil
	}
	cd := &widget.ChartData{Kind: c.Type}
	fields := seriesFields(c)

	byGrouping := c.Category == "" || (len(spec.Groupings) > 0 && c.Category == spec.Groupings[0])
	if byGrouping {
		if len(res.Groups) == 0 {
			return nil
		}
		for _, g := range res.Groups {
			cd.XAxis = append(cd.XAxis, presentation.groupLabel(g.Field, g.Key))
		}
		for _, sf := range fields {
			s := widget.ChartSeries{Name: sf}
			for _, g := range res.Groups {
				s.Data = append(s.Data, composeFloat(g.Subtotals[sf]))
			}
			cd.Series = append(cd.Series, s)
		}
		return widget.EChartsOption(cd)
	}

	// Category != верхней группировки: свод по произвольному полю. Соблюдаем тот
	// же потолок строк, что и таблица (res.RowCount = число строк после cap),
	// иначе диаграмма агрегировала бы больше данных, чем показано в отчёте.
	if len(rows) > res.RowCount {
		rows = rows[:res.RowCount]
	}
	keys, subtotals := compose.GroupByField(rows, spec, c.Category, ev)
	if len(keys) == 0 {
		return nil
	}
	for _, k := range keys {
		cd.XAxis = append(cd.XAxis, fmtVal(k))
	}
	for _, sf := range fields {
		s := widget.ChartSeries{Name: sf}
		for _, k := range keys {
			s.Data = append(s.Data, composeFloat(subtotals[k][sf]))
		}
		cd.Series = append(cd.Series, s)
	}
	return widget.EChartsOption(cd)
}

// seriesFields выбирает поля рядов: круговая — один ряд по первому показателю,
// столбцы/линия — все ряды.
func seriesFields(c *report.ChartSpec) []string {
	if c.Type == "pie" {
		if sf := firstSeries(c); sf != "" {
			return []string{sf}
		}
		return nil
	}
	return c.Series
}

func firstSeries(c *report.ChartSpec) string {
	if len(c.Series) > 0 {
		return c.Series[0]
	}
	return ""
}

// composeFloat приводит значение показателя к float64 для графика и Excel.
func composeFloat(v any) float64 {
	if d, ok := compose.ExportToDecimal(v); ok {
		f, _ := d.Float64()
		return f
	}
	return 0
}

// reportDetailLinkLabelKey — служебный ключ строки отчёта с представлением
// ссылки из колонки detail_link: сама колонка хранит UUID для перехода «→».
const reportDetailLinkLabelKey = "_ob_detail_link_label"

// detailFieldValue — значение поля детальной записи. Поле, которое служит и
// detail_link, показывается представлением ссылки, а не её UUID.
func detailFieldValue(spec *report.Composition, detail *compose.DetailRow, field string) any {
	if _, ok := detail.ReferenceLabel(field); ok {
		return detailMeasureValue(detail, field)
	}
	if spec != nil && spec.DetailLink != "" && strings.EqualFold(field, spec.DetailLink) {
		if label, ok := detail.Values[reportDetailLinkLabelKey]; ok {
			return label
		}
	}
	return detail.Values[field]
}

func detailMeasureValue(detail *compose.DetailRow, field string) any {
	value := detail.Values[field]
	if label, ok := detail.ReferenceLabel(field); ok && value != nil {
		return label
	}
	return value
}

// detailFieldTitle — заголовок колонки детальной записи (пустой = имя поля).
func detailFieldTitle(d report.DetailField) string {
	if d.Title != "" {
		return d.Title
	}
	return d.Field
}

// groupLabel — подпись группы отчёта. Ключ группы-даты (НачалоДня, НачалоЧаса,
// поле-дата) приходит и time.Time, и строкой SQLite («2026-09-01 12:00:00») —
// показывается как дата детальной записи, по-русски: «01.09.2026 12:00:00».
// Путь группы (data-group) строится по сырому ключу и от подписи не зависит.
func groupLabel(v any) string { return fmtDetailVal(v) }

// fmtDetailVal — значение поля детальной записи: дата — по-русски в местном
// времени приложения (время, только если оно есть), остальное — как fmtVal.
// Момент приходит и time.Time (в зоне драйвера: SQLite — UTC), и строкой
// (колонка запроса без типа, «2026-11-20T09:00:00Z»): обе формы — одна дата.
func fmtDetailVal(v any) string {
	return fmtDetailValInLocation(v, time.Local)
}

func fmtDetailValInLocation(v any, loc *time.Location) string {
	t, ok := detailMoment(v)
	if text, isText := v.(string); isText && len(text) == len("2006-01-02") && ok && loc != time.Local {
		// Calendar-only text already denotes a date, regardless of report zone.
		return t.Format("02.01.2006")
	}
	if !ok {
		return reportValue(v)
	}
	if t.IsZero() {
		return ""
	}
	t = t.In(loc)
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t.Format("02.01.2006")
	}
	return t.Format("02.01.2006 15:04:05")
}

// detailMoment распознаёт момент: time.Time или строку, начинающуюся с
// ГГГГ-ММ-ДД и разбираемую как момент. Прочие строки остаются текстом.
func detailMoment(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case string:
		if len(x) < 10 || x[4] != '-' || x[7] != '-' {
			return time.Time{}, false
		}
		for _, i := range []int{0, 1, 2, 3, 5, 6, 8, 9} {
			if x[i] < '0' || x[i] > '9' {
				return time.Time{}, false
			}
		}
		return query.ToDateValue(x)
	}
	return time.Time{}, false
}

// Do not change fmtVal: drilldowns and group paths need the original keys.
func reportValue(v any) string {
	if format1c.ReportNumber(v) {
		return format1c.GroupReportDigits(format1c.ReportDecimal(v))
	}
	return fmtVal(v)
}

func reportNumberCell(v any) string {
	switch n := v.(type) {
	case float64:
		if math.Trunc(n) == n {
			return reportValue(n)
		}
		return format1c.GroupReportDigits(fmtReportCell(v))
	case float32:
		return format1c.GroupReportDigits(fmtReportCell(v))
	}
	if format1c.ReportNumber(v) {
		return reportValue(v)
	}
	return fmtReportCell(v)
}

func fmtVal(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(format1c.DisplayValue(v))
}

// fmtMeasure форматирует значение показателя с учётом поля Format.
// Без маски группируем только числовые значения.
func fmtMeasure(v any, m report.Measure) string {
	if m.Format != "" {
		if d, ok := compose.ExportToDecimal(v); ok {
			return format1c.GroupReportDigits(compose.FormatNumber(d, m.Format))
		}
	}
	return reportValue(v)
}

// pathSeg экранирует сегмент пути группы для data-group/data-parent. Без этого
// «/» внутри значения группировки ломает префиксное сопоставление при
// сворачивании: сиблинг «A/Б» (data-group "/A/Б") ложно прятался при
// сворачивании «A» (селектор [data-group^="/A/"]). Видимая подпись — сырая.
func pathSeg(s string) string {
	s = strings.ReplaceAll(s, "%", "%25")
	return strings.ReplaceAll(s, "/", "%2F")
}
