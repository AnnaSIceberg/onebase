package sheet

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/csssafe"
)

//go:embed tabular_column_resize.js
var tabularColumnResizeJS string

// ColumnResizeScript is shared by spreadsheet views and HTML report results.
func ColumnResizeScript() string {
	return tabularColumnResizeJS
}

//go:embed tabular_cell_open.js
var tabularCellOpenJS string

// HTMLOptions — параметры HTML-рендера табличного документа.
// BackURL: если задан, кнопка «Назад» ведёт по ссылке, иначе history.back().
// PDFURL: если задан, кнопка «PDF» в тулбаре ведёт на серверный PDF-endpoint;
// при пустом PDFURL вывод бит-в-бит совпадает с прежним (кнопка → window.print()).
// Точная семантика повторяет прежний toHTML из interpreter.
type HTMLOptions struct {
	Title                 string
	RowCountLabel         string
	CellTextFlow          bool
	BackURL               string
	PDFURL                string
	PrintURL              string // native PDF print preview for uniformly scaled documents
	XLSXURL               string
	Embedded              bool
	FillViewport          bool // screen-only worksheet grid below the data
	PlainRows             bool
	Compact               bool
	CompactToolbar        bool
	ParentDrilldown       bool
	DoubleClickReferences bool
	DrilldownURL          func(row, col int) string
}

// HTMLString рендерит документ в HTML, используя BackURL из самого документа.
// Удобная обёртка над HTML(HTMLOptions{BackURL: d.BackURL}).
func (d *Document) HTMLString() string {
	return d.HTML(HTMLOptions{BackURL: d.BackURL})
}

// HTML конвертирует документ в HTML-представление (перенос toHTML без изменений
// поведения: тулбар, стили, таблица со спанами через карту covered).
func (d *Document) HTML(opts HTMLOptions) string {
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html>
<html lang="ru">
<head>
<meta charset="UTF-8">
`)
	title := opts.Title
	if title == "" {
		title = "Табличный документ"
	}
	fmt.Fprintf(&sb, "<title>%s</title>\n", escapeHTML(title))
	if opts.Title != "" {
		fmt.Fprintf(&sb, `<meta name="ob-tab-title" content="%s">`+"\n", escapeHTML(title))
	}
	sb.WriteString(`<style>
*{box-sizing:border-box;margin:0;padding:0}
@page{margin:1cm}
body{font-family:'Times New Roman',Times,serif;font-size:10pt;color:#000;padding:0}
.doc-toolbar{position:sticky;top:0;z-index:10;background:#f5f5f5;border-bottom:1px solid #ddd;padding:8px 16px;display:flex;gap:8px;align-items:center;font-family:Arial,sans-serif;font-size:13px}
.doc-toolbar button,.doc-toolbar a.btn{padding:6px 16px;border:1px solid #bbb;border-radius:4px;background:#fff;cursor:pointer;font-size:13px;text-decoration:none;color:#333;display:inline-block}
.doc-toolbar button:hover,.doc-toolbar a.btn:hover{background:#e8e8e8}
.doc-toolbar .btn-back{margin-right:auto}
.doc-toolbar .btn-print{background:#4a9;color:#fff;border-color:#4a9}
.doc-toolbar .btn-print:hover{background:#398}
.doc-content{padding:20px}
table{border-collapse:collapse;width:auto}
td,th{border:1px solid #cbd5e1;padding:3px 6px;empty-cells:show;font-size:13px}
`)
	if d.HideGrid && opts.CellTextFlow {
		sb.WriteString("td,th{border:none}\n")
	}
	if opts.CellTextFlow {
		sb.WriteString(cellTextFlowCSS)
	}
	if opts.DoubleClickReferences {
		sb.WriteString(`td a[data-sheet-reference]{color:inherit;text-decoration:none;cursor:pointer}
td:has(a[data-sheet-reference]):hover{cursor:pointer;box-shadow:inset 0 0 0 100vmax #3b82f615}
`)
	}
	if !opts.PlainRows {
		sb.WriteString("tr:nth-child(even) td{background:#f8fafc}\n")
	}
	if opts.Compact {
		sb.WriteString(".doc-toolbar{padding:3px 6px;gap:4px;font-size:12px}\n.doc-toolbar button,.doc-toolbar a.btn{padding:2px 7px;font-size:12px}\n.doc-content{padding:4px}\n")
	}
	if opts.CompactToolbar {
		sb.WriteString(`.doc-toolbar-compact{padding:3px 8px;gap:5px;flex-wrap:wrap;font-size:12px}
.doc-toolbar.doc-toolbar-compact button,.doc-toolbar-compact a.btn{padding:2px 8px;font-size:12px;line-height:18px;white-space:nowrap}
`)
	}
	sb.WriteString(`@media print{.doc-toolbar{display:none}.doc-content{padding:0}}`)
	if opts.FillViewport {
		sb.WriteString(`
@media screen{
  body.sheet-fill-viewport{display:flex;flex-direction:column;height:100vh;overflow:hidden}
  body.sheet-fill-viewport .doc-toolbar{flex:none}
  body.sheet-fill-viewport .doc-content{display:flex;flex:1;flex-direction:column;min-height:0;overflow:auto;padding-bottom:0}
  body.sheet-fill-viewport .doc-content>table{flex:none;align-self:flex-start}
  body.sheet-fill-viewport .doc-content::after{
    content:"";flex:1 0 0;
    background-image:linear-gradient(to right,#e2e8f0 1px,transparent 1px),linear-gradient(to bottom,#e2e8f0 1px,transparent 1px);
    background-size:96px 24px
  }
}
`)
	}
	// richtext-CSS (план 65, этап 3) добавляется ТОЛЬКО когда в документе есть
	// ячейка с RichHTML — иначе вывод бит-в-бит совпадает с прежним (golden).
	if d.hasRichContent() {
		sb.WriteString("\n.rich img{max-width:100%;height:auto}\n.rich p{margin:0 0 .3em}\n.rich ul,.rich ol{margin:0 0 .3em 1.2em}")
	}
	sb.WriteString(`
</style>
</head>
<body`)
	switch {
	case d.ViewHeaderStart > 0 && opts.FillViewport:
		sb.WriteString(` class="sheet-viewport sheet-fill-viewport"`)
	case d.ViewHeaderStart > 0:
		sb.WriteString(` class="sheet-viewport"`)
	case opts.FillViewport:
		sb.WriteString(` class="sheet-fill-viewport"`)
	}
	sb.WriteString(`>
<div class="doc-toolbar`)
	if opts.CompactToolbar {
		sb.WriteString(" doc-toolbar-compact")
	}
	sb.WriteString(`">
`)
	// Кнопка «Назад»: ссылка на документ если задан BackURL, иначе history.back().
	if opts.Embedded {
		// An embedded native form field needs no independent history control.
	} else if opts.BackURL != "" {
		sb.WriteString(`<a class="btn btn-back" href="` + escapeHTML(opts.BackURL) + `">&#8592; Назад</a>`)
	} else {
		sb.WriteString(`<button class="btn-back" onclick="history.back()">&#8592; Назад</button>`)
	}
	if opts.RowCountLabel != "" {
		fmt.Fprintf(&sb, `<output data-ob-report-row-count style="font-weight:600;white-space:nowrap">%s</output>`, escapeHTML(opts.RowCountLabel))
	}
	if opts.PrintURL != "" {
		sb.WriteString(`
<a class="btn btn-print" target="_blank" rel="noopener" href="` + escapeHTML(opts.PrintURL) + `">&#128424; Печать</a>
`)
	} else {
		sb.WriteString(`
<button class="btn-print" onclick="window.print()">&#128424; Печать</button>
`)
	}
	// Кнопка «PDF»: при заданном PDFURL — ссылка на серверный PDF, иначе
	// прежнее поведение (window.print()) — бит-в-бит как раньше.
	if opts.PDFURL != "" {
		sb.WriteString(`<a class="btn" href="` + escapeHTML(opts.PDFURL) + `">&#128196; PDF</a>`)
	} else {
		sb.WriteString(`<button onclick="window.print()">&#128196; PDF</button>`)
	}
	if opts.XLSXURL != "" {
		label := "XLSX"
		if opts.Compact || opts.DoubleClickReferences {
			label = "Excel"
		}
		sb.WriteString(`<a class="btn" href="` + escapeHTML(opts.XLSXURL) + `">` + label + `</a>`)
	}
	sb.WriteString(`
</div>
<div class="doc-content">
<table`)
	frozen := (opts.XLSXURL != "" || len(d.Groups) > 0) && (d.FreezeRows > 0 || d.FreezeCols > 0)
	if frozen {
		sb.WriteString(` class="sheet-frozen"`)
	}
	maxRow, maxCol := d.ContentBounds()
	groupRows := d.htmlGroupRows(maxRow)
	fitted := d.FittedTableFirstRow > 0
	if fitted {
		width := 0.0
		for col := 0; col <= maxCol; col++ {
			width += d.fittedHTMLColumnWidth(col)
		}
		fmt.Fprintf(&sb, ` style="table-layout:fixed;width:%gpx"`, width)
	}
	sb.WriteByte('>')
	resizeColumns := opts.XLSXURL != ""
	if resizeColumns || frozen || fitted {
		sb.WriteString("<colgroup data-sheet-columns>")
		for col := 0; col <= maxCol; col++ {
			if fitted {
				fmt.Fprintf(&sb, `<col style="width:%gpx">`, d.fittedHTMLColumnWidth(col))
			} else {
				sb.WriteString("<col>")
			}
		}
		sb.WriteString("</colgroup>")
	}
	hasDrilldown := false

	// Ячейки, перекрытые colspan/rowspan.
	covered := make(map[CellKey]bool)

	for row := 0; row <= maxRow; row++ {
		if opts.XLSXURL != "" || len(d.Groups) > 0 {
			fmt.Fprintf(&sb, `<tr data-sheet-row="%d">`, row)
		} else {
			sb.WriteString("<tr>")
		}
		firstCell := true
		for col := 0; col <= maxCol; col++ {
			if covered[CellKey{row, col}] {
				continue
			}

			cell := d.GetCell(row, col)
			if d.HideGrid && cell != nil && !hasPerSideBorders(cell) && cell.Border == "all" {
				copy := *cell
				copy.Border = "none"
				cell = &copy
			}
			// Эффективные размеры: колоночная/строчная (1-based индексы на
			// Document) имеют приоритет, иначе — индивидуальный размер ячейки.
			width := d.ColWidths[col+1]
			if width == 0 && cell != nil {
				width = cell.Width
			}
			if fitted && cell != nil && cell.ColSpan > 1 {
				width = 0
			}
			height := d.RowHeights[row+1]
			if height == 0 && cell != nil {
				height = cell.Height
			}

			var attrs, style string
			if resizeColumns || opts.CellTextFlow || frozen {
				attrs = fmt.Sprintf(` data-sheet-col="%d"`, col)
			}

			if cell != nil {
				style = buildCellStyle(cell, width, height)
				if cell.ColSpan > 1 {
					attrs += fmt.Sprintf(` colspan="%d"`, cell.ColSpan)
					for c := col + 1; c < col+cell.ColSpan; c++ {
						covered[CellKey{row, c}] = true
					}
				}
				if opts.CellTextFlow && cell.RowSpan > 1 && cell.ColSpan > 1 {
					for r := row + 1; r < row+cell.RowSpan; r++ {
						for c := col + 1; c < col+cell.ColSpan; c++ {
							covered[CellKey{r, c}] = true
						}
					}
				}
				if cell.RowSpan > 1 {
					attrs += fmt.Sprintf(` rowspan="%d"`, cell.RowSpan)
					for r := row + 1; r < row+cell.RowSpan; r++ {
						covered[CellKey{r, col}] = true
					}
				}
			} else {
				style = sizeStyle(width, height)
			}

			text := ""
			if cell != nil {
				if cell.RichHTML != "" {
					// richtext-контент (план 65, этап 3): выводим как HTML-блок
					// БЕЗ экранирования — контракт Cell.RichHTML требует, чтобы он
					// был предварительно санитизирован вызывающим (printform).
					// Контейнер ограничивает контент шириной ячейки и переносит
					// длинные строки/картинки, чтобы richtext не разъезжался.
					text = `<div class="rich" style="overflow-wrap:break-word;word-break:break-word">` + cell.RichHTML + `</div>`
				} else {
					text = escapeHTML(cell.DisplayText())
				}
				if img := pictureHTML(cell.Picture); img != "" {
					text += img
				}
				if (cell.Drilldown != nil || (cell.DrilldownPayload != nil && opts.ParentDrilldown)) && opts.DrilldownURL != nil {
					hasDrilldown = true
					linkStyle := ""
					// Explicit safe cell color also applies to its drilldown text. Keep the
					// ordinary browser link color when the cell has no valid explicit color.
					if opts.DoubleClickReferences {
						linkStyle = ` data-sheet-reference="1"`
					}
					if safeColor(cell.TextColor) != "" {
						linkStyle += ` style="color:inherit"`
					}
					text = `<a data-sheet-drilldown="1" target="_blank" rel="noopener"` + linkStyle + ` href="` + escapeHTML(opts.DrilldownURL(row, col)) + `">` + text + `</a>`
				}
			}

			groupLabel := firstCell && groupRows != nil && groupRows[row].level > 0 &&
				(groupRows[row].header || (text != "" && cell != nil && (cell.Align == "" || cell.Align == "left")))
			firstCell = false
			if groupLabel {
				if style != "" {
					style += ";"
				}
				style += fmt.Sprintf("text-align:left;padding-inline-start:%dpx", groupRows[row].padding())
			}
			if opts.CellTextFlow && cell != nil && text != "" && cell.RichHTML == "" && cell.Picture == "" {
				if groupLabel || (fitted && row >= d.FittedTableFirstRow-1) || cell.WrapText || cell.ColSpan > 1 || cell.RowSpan > 1 {
					attrs += ` class="sheet-wrap-text"`
				} else {
					end := col
					if width > 0 && (cell.Align == "" || cell.Align == "left") {
						end = d.textFlowEnd(row, col, maxCol, covered)
					}
					flow := ""
					if end > col {
						flow = fmt.Sprintf(` data-sheet-flow-end="%d"`, end)
					}
					if end > col {
						attrs += ` class="sheet-flow-cell sheet-flow-spill"`
					} else if width > 0 {
						attrs += ` class="sheet-flow-cell"`
					}
					text = `<div class="sheet-flow"` + flow + `><span>` + text + `</span></div>`
				}
			}
			if attrs != "" || style != "" {
				fmt.Fprintf(&sb, "<td%s style=\"%s\">%s</td>", attrs, style, text)
			} else {
				fmt.Fprintf(&sb, "<td>%s</td>", text)
			}
		}
		sb.WriteString("</tr>\n")
	}
	sb.WriteString("</table>\n</div>\n")
	if opts.XLSXURL != "" || len(d.Groups) > 0 {
		d.viewerScript(&sb, opts.ParentDrilldown)
	}
	if resizeColumns {
		sb.WriteString(`<style>.sheet-column-widths-set td{word-break:normal;overflow-wrap:normal}</style><script>`)
		sb.WriteString(tabularColumnResizeJS)
		sb.WriteString("</script>")
	}
	if opts.CellTextFlow {
		sb.WriteString(cellTextFlowScript)
	}
	if hasDrilldown {
		sb.WriteString("<script>")
		sb.WriteString(tabularCellOpenJS)
		sb.WriteString("</script>")
	}
	sb.WriteString(`</body>
</html>`)
	return sb.String()
}

// hasRichContent сообщает, есть ли в документе хотя бы одна ячейка с richtext-
// контентом (Cell.RichHTML). Используется HTML-рендером, чтобы добавлять
// richtext-CSS только при необходимости — вывод документов без richtext остаётся
// бит-в-бит прежним (golden, план 65, этап 3).
func (d *Document) hasRichContent() bool {
	for _, cell := range d.Cells {
		if cell != nil && cell.RichHTML != "" {
			return true
		}
	}
	return false
}

// buildCellStyle строит CSS-стиль ячейки. width/height — эффективные размеры
// (колоночная/строчная с Document либо индивидуальная ячейки), вычислены вызывающим.
func buildCellStyle(cell *Cell, width, height float64) string {
	var styles []string

	if cell.Align != "" && cell.Align != "left" {
		styles = append(styles, "text-align:"+cell.Align)
	}
	if cell.Vertical != "" && cell.Vertical != "top" {
		styles = append(styles, "vertical-align:"+cell.Vertical)
	}
	if cell.Bold {
		styles = append(styles, "font-weight:bold")
	}
	if cell.Italic {
		styles = append(styles, "font-style:italic")
	}
	if cell.Underline {
		styles = append(styles, "text-decoration:underline")
	}
	if cell.FontSize > 0 && cell.FontSize != 10 {
		styles = append(styles, fmt.Sprintf("font-size:%dpt", cell.FontSize))
	}
	if cell.FontFamily != "" && cell.FontFamily != "Times New Roman" {
		if safe := safeFontFamily(cell.FontFamily); safe != "" {
			styles = append(styles, "font-family:"+safe)
		}
	}
	if width > 0 {
		styles = append(styles, fmt.Sprintf("width:%.2fpx", width))
	}
	if height > 0 {
		styles = append(styles, fmt.Sprintf("height:%.2fpx", height))
	}
	if cell.BackColor != "" {
		if safe := safeColor(cell.BackColor); safe != "" {
			styles = append(styles, "background-color:"+safe)
		}
	}
	if cell.TextColor != "" {
		if safe := safeColor(cell.TextColor); safe != "" {
			styles = append(styles, "color:"+safe)
		}
	}
	styles = append(styles, borderStyles(cell)...)

	return strings.Join(styles, ";")
}

// borderStyles возвращает CSS-объявления рамок ячейки. Per-side границы
// (BorderLeft/Top/Right/Bottom) имеют приоритет над legacy-пресетом Border:
// при наличии хотя бы одной стороны переопределяются все четыре, иначе
// применяется таблично-широкая рамка (Border == "none" → border:none).
func borderStyles(cell *Cell) []string {
	color := safeColor(cell.BorderColor)
	if hasPerSideBorders(cell) {
		return []string{
			"border-left:" + cssBorder(cell.BorderLeft, color),
			"border-top:" + cssBorder(cell.BorderTop, color),
			"border-right:" + cssBorder(cell.BorderRight, color),
			"border-bottom:" + cssBorder(cell.BorderBottom, color),
		}
	}
	switch strings.ToLower(strings.TrimSpace(cell.Border)) {
	case "none":
		return []string{"border:none"}
	case "hair", "medium", "thick":
		return []string{"border:" + cssBorder(cell.Border, color)}
	case "all", "thin":
		if color != "" {
			return []string{"border:" + cssBorder("thin", color)}
		}
	}
	return nil
}

// hasPerSideBorders сообщает, задана ли хотя бы одна сторона рамки.
func hasPerSideBorders(cell *Cell) bool {
	return cell.BorderLeft != "" || cell.BorderTop != "" ||
		cell.BorderRight != "" || cell.BorderBottom != ""
}

// cssBorder переводит пресет стороны в CSS-объявление рамки.
func cssBorder(side, color string) string {
	if color == "" {
		color = "#000"
	}
	switch strings.ToLower(strings.TrimSpace(side)) {
	case "", "none":
		return "none"
	case "medium":
		return "1.5px solid " + color
	case "thick":
		return "2px solid " + color
	case "hair":
		return "0.25pt solid " + color
	default: // thin
		return "1px solid " + color
	}
}

// sizeStyle строит CSS только из размеров — для пустой (несуществующей) ячейки
// в пределах содержимого, где задана колоночная ширина / строчная высота.
func sizeStyle(width, height float64) string {
	var styles []string
	if width > 0 {
		styles = append(styles, fmt.Sprintf("width:%.2fpx", width))
	}
	if height > 0 {
		styles = append(styles, fmt.Sprintf("height:%.2fpx", height))
	}
	return strings.Join(styles, ";")
}

// escapeHTML экранирует спецсимволы HTML (&, <, >, ").
func escapeHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	return s
}

// safeColor возвращает значение цвета без изменений, если оно соответствует
// #hex, rgb()/rgba() или известному CSS-имени цвета. Иначе — "".
// Цель: не допустить разрыва атрибута style через YAML с кавычками / тегами.
func safeColor(s string) string {
	return csssafe.Color(s)
}

// pictureHTML рендерит картинку ячейки в <img>, ограниченный размерами ячейки
// (max-width/max-height:100%). Поддерживаются data-URI картинок и http(s)-URL;
// прочие строки игнорируются (без файловых путей/произвольных схем — защита от
// инъекции через src). src экранируется как HTML-атрибут. Возвращает "" для
// неподдерживаемого/пустого Picture.
func pictureHTML(pic string) string {
	switch classifyPicture(pic) {
	case picDataURI, picURL:
		return `<img src="` + escapeHTML(strings.TrimSpace(pic)) +
			`" style="max-width:100%;max-height:100%;display:block" alt="">`
	default:
		return ""
	}
}

// safeFontFamily вырезает из font-family символы, способные разорвать
// атрибут style: " ' < > ; (инъекция через YAML).
func safeFontFamily(s string) string {
	return csssafe.FontFamily(s)
}
