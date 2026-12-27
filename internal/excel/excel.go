package excel

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ivantit66/onebase/internal/format1c"
	"github.com/xuri/excelize/v2"

	oblog "github.com/ivantit66/onebase/internal/logging"
)

// closeBook освобождает временные файлы excelize. Книга к этому моменту уже
// сериализована, поэтому ошибка вторична — но не молчит.
func closeBook(f *excelize.File) {
	if err := f.Close(); err != nil {
		oblog.Component("excel").Debug("не удалось закрыть книгу excelize", "err", err)
	}
}

// ExportList builds an xlsx workbook from headers + rows and returns the raw bytes.
// Cells are formatted: dates → "ДД.ММ.ГГГГ", numbers → right-aligned.
func ExportList(cols []string, rows [][]any) ([]byte, error) {
	return ExportListWithRowStyles(cols, rows, nil)
}

// RowStyle is output presentation, never a replacement for the cell's numeric
// type, alignment, border or value. Unstyled lists keep their existing output.
type RowStyle struct {
	Background string
	Bold       bool
}

var rowColorRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ListPresentation optionally keeps report text in its cell and applies
// column alignment to formatted values, including numbers stored as text.
type ListPresentation struct {
	GroupNumbers    bool
	Heading         string
	ColumnAlignment map[int]string
	WrapText        bool
	KeepWords       bool
}

func ExportListWithRowStyles(cols []string, rows [][]any, rowStyles []RowStyle, presentation ...ListPresentation) ([]byte, error) {
	var layout ListPresentation
	if len(presentation) > 0 {
		layout = presentation[0]
	}
	var out bytes.Buffer
	if err := writeList(&out, cols, rows, rowStyles, layout); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// reportListColumnWidth keeps whole words visible while allowing long phrases to wrap.
func reportListColumnWidth(header string, rows [][]any, column int) float64 {
	maxLine, maxWord := 0, 0
	measure := func(value string) {
		for _, line := range strings.Split(value, "\n") {
			maxLine = max(maxLine, utf8.RuneCountInString(line))
		}
		for _, word := range strings.Fields(value) {
			maxWord = max(maxWord, utf8.RuneCountInString(word))
		}
	}
	measure(header)
	for _, row := range rows {
		if column >= len(row) || row[column] == nil {
			continue
		}
		if date, ok := row[column].(time.Time); ok {
			measure(date.Format("02.01.2006"))
		} else {
			measure(fmt.Sprint(format1c.DisplayValue(row[column])))
		}
	}
	return min(255, max(8, float64(max(maxWord, min(maxLine, 40)))*1.3+2))
}

// listStyles registers the shared list-export cell styles on f and returns their
// IDs: bold frozen header, bordered data cell, and right-aligned number cell.
// Shared by ExportList and WriteList so both render identically.
// Ошибки NewStyle игнорируются намеренно: excelize возвращает при них нулевой
// идентификатор, то есть оформление по умолчанию. Последствие чисто
// косметическое — рамки и выравнивание, — и ронять из-за него готовую выгрузку
// было бы хуже, чем отдать её без разметки.
func listStyles(f *excelize.File) (bold, cell, num int) {
	bold, _ = f.NewStyle(&excelize.Style{
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"E2E8F0"}, Pattern: 1},
		Font:      &excelize.Font{Bold: true},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border: []excelize.Border{
			{Type: "left", Color: "CBD5E1", Style: 1},
			{Type: "right", Color: "CBD5E1", Style: 1},
			{Type: "top", Color: "CBD5E1", Style: 1},
			{Type: "bottom", Color: "CBD5E1", Style: 1},
		},
	})
	cell, _ = f.NewStyle(&excelize.Style{
		Alignment: &excelize.Alignment{Vertical: "top", WrapText: false},
		Border: []excelize.Border{
			{Type: "left", Color: "E2E8F0", Style: 1},
			{Type: "right", Color: "E2E8F0", Style: 1},
			{Type: "top", Color: "E2E8F0", Style: 1},
			{Type: "bottom", Color: "E2E8F0", Style: 1},
		},
	})
	num, _ = f.NewStyle(&excelize.Style{
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "top"},
		Border: []excelize.Border{
			{Type: "left", Color: "E2E8F0", Style: 1},
			{Type: "right", Color: "E2E8F0", Style: 1},
			{Type: "top", Color: "E2E8F0", Style: 1},
			{Type: "bottom", Color: "E2E8F0", Style: 1},
		},
	})
	return
}

// WriteList streams an xlsx workbook (headers + rows) straight to w with a
// StreamWriter, so neither the full cell model nor the finished file is held in
// memory — unlike ExportList, which returns the whole workbook as a []byte. Same
// visual result as ExportList (bold frozen header, bordered cells, right-aligned
// numbers, dd.mm.yyyy dates, approximate auto column width). Use it for large
// HTTP exports. rows is expected to already be in memory here, so scanning it for
// column widths costs time but not extra memory. План 111 (P2-3).
//
// StreamWriter requires ascending row order and column widths set before any
// row; SetRow errors surface before any bytes reach w, so a caller can still
// send an error status as long as it has not written to w yet.
func WriteList(w io.Writer, cols []string, rows [][]any) error {
	return writeList(w, cols, rows, nil, ListPresentation{})
}

func writeList(w io.Writer, cols []string, rows [][]any, rowStyles []RowStyle, layout ListPresentation) error {
	f := excelize.NewFile()
	defer closeBook(f)

	name := "Лист1"
	if err := f.SetSheetName("Sheet1", name); err != nil {
		return err
	}
	if err := setListUsedRange(f, name, cols, rows); err != nil {
		return err
	}
	boldStyle, cellStyle, numStyle := listStyles(f)
	type styleKey struct {
		base  int
		row   RowStyle
		align string
	}
	numberStyles := make(map[string]int)
	styled := make(map[styleKey]int)
	rowStyleID := func(base int, row RowStyle, align string) (int, error) {
		if row.Background != "" && !rowColorRE.MatchString(row.Background) {
			return 0, fmt.Errorf("invalid row background color: expected #RRGGBB")
		}
		key := styleKey{base: base, row: row, align: align}
		if id, ok := styled[key]; ok {
			return id, nil
		}
		style, err := f.GetStyle(base)
		if err != nil {
			return 0, err
		}
		if align != "" || layout.WrapText {
			alignment := excelize.Alignment{Vertical: "top"}
			if style.Alignment != nil {
				alignment = *style.Alignment
			}
			if align != "" {
				alignment.Horizontal = align
			}
			alignment.WrapText = layout.WrapText || alignment.WrapText
			style.Alignment = &alignment
		}
		if row.Background != "" {
			style.Fill = excelize.Fill{Type: "pattern", Color: []string{strings.TrimPrefix(row.Background, "#")}, Pattern: 1}
		}
		if row.Bold {
			font := excelize.Font{Bold: true}
			if style.Font != nil {
				font = *style.Font
				font.Bold = true
			}
			style.Font = &font
		}
		id, err := f.NewStyle(style)
		if err == nil {
			styled[key] = id
		}
		return id, err
	}

	sw, err := f.NewStreamWriter(name)
	if err != nil {
		return err
	}
	var widths []float64
	if layout.KeepWords {
		widths = make([]float64, len(cols))
		for i, col := range cols {
			widths[i] = reportListColumnWidth(col, rows, i)
		}
	} else {
		widths = listColumnWidths(cols, rows)
	}
	for i, width := range widths {
		if err := sw.SetColWidth(i+1, i+1, width); err != nil {
			return err
		}
	}
	headerRow := 1
	if layout.Heading != "" {
		headerRow++
	}
	if err := sw.SetPanes(&excelize.Panes{
		Freeze: true, YSplit: headerRow, TopLeftCell: fmt.Sprintf("A%d", headerRow+1), ActivePane: "bottomLeft",
	}); err != nil {
		return err
	}
	headerStyle := boldStyle
	headerOpts := excelize.RowOpts{Height: 22}
	if layout.KeepWords {
		headerStyle, err = rowStyleID(boldStyle, RowStyle{}, "")
		if err != nil {
			return err
		}
		headerOpts = excelize.RowOpts{}
	}
	header := make([]any, len(cols))
	for i, col := range cols {
		header[i] = excelize.Cell{StyleID: headerStyle, Value: col}
	}
	if layout.Heading != "" {
		if len(cols) > 1 {
			end, err := excelize.CoordinatesToCellName(len(cols), 1)
			if err != nil {
				return err
			}
			if err := sw.MergeCell("A1", end); err != nil {
				return err
			}
		}
		if err := sw.SetRow("A1", []any{excelize.Cell{StyleID: boldStyle, Value: layout.Heading}}, excelize.RowOpts{Height: 36}); err != nil {
			return err
		}
	}
	if err := sw.SetRow(fmt.Sprintf("A%d", headerRow), header, headerOpts); err != nil {
		return err
	}

	dataOpts := excelize.RowOpts{Height: 18}
	if layout.WrapText {
		dataOpts = excelize.RowOpts{}
	}
	var cells []any
	for ri, row := range rows {
		if cap(cells) < len(row) {
			cells = make([]any, len(row))
		} else {
			cells = cells[:len(row)]
		}
		var rowStyle RowStyle
		if ri < len(rowStyles) {
			rowStyle = rowStyles[ri]
		}
		for ci, value := range row {
			style := cellStyle
			switch v := value.(type) {
			case time.Time:
				value = v.Format("02.01.2006")
			case float64, float32, int, int32, int64, uint, uint32, uint64:
				style = numStyle
				if layout.GroupNumbers {
					mask := format1c.ReportExcelMask(value)
					if id, ok := numberStyles[mask]; ok {
						style = id
					} else {
						st, e := f.GetStyle(numStyle)
						if e != nil {
							return e
						}
						st.CustomNumFmt = &mask
						style, err = f.NewStyle(st)
						if err != nil {
							return err
						}
						numberStyles[mask] = style
					}
				}
			case nil:
				value = ""
			case string:
				// Text is already in its display form.
			default:
				value = fmt.Sprint(format1c.DisplayValue(value))
				if layout.GroupNumbers && format1c.ReportNumber(v) {
					value = format1c.GroupReportDigits(format1c.ReportDecimal(v))
				}
			}
			if align := layout.ColumnAlignment[ci]; align != "" || rowStyle.Background != "" || rowStyle.Bold || layout.WrapText {
				style, err = rowStyleID(style, rowStyle, align)
				if err != nil {
					return err
				}
			}
			cells[ci] = excelize.Cell{StyleID: style, Value: value}
		}
		cellRef, _ := excelize.CoordinatesToCellName(1, ri+headerRow+1)
		if err := sw.SetRow(cellRef, cells, dataOpts); err != nil {
			return err
		}
	}
	if err := sw.Flush(); err != nil {
		return err
	}
	return f.Write(w)
}

const listLongestLineLimit = 64

func listColumnWidths(cols []string, rows [][]any) []float64 {
	lengths := make([]int, len(cols))
	for i, col := range cols {
		lengths[i] = longestListLine(col)
	}
	for _, row := range rows {
		for i, value := range row[:min(len(row), len(lengths))] {
			if lengths[i] < listLongestLineLimit {
				lengths[i] = max(lengths[i], listValueWidth(value))
			}
		}
	}
	widths := make([]float64, len(lengths))
	for i, length := range lengths {
		widths[i] = max(10, float64(length)*1.1+2)
	}
	return widths
}

func listValueWidth(value any) int {
	switch v := value.(type) {
	case time.Time:
		return len("02.01.2006")
	case nil:
		return 0
	case string:
		return longestListLine(v)
	default:
		return longestListLine(fmt.Sprint(format1c.DisplayValue(v)))
	}
}

func longestListLine(text string) int {
	line, longest := 0, 0
	for _, r := range text {
		switch r {
		case '\n':
			longest = max(longest, line)
			line = 0
		case '\r':
		case '\t':
			line += 4
		default:
			line++
		}
		if line >= listLongestLineLimit {
			return listLongestLineLimit
		}
	}
	return max(longest, line)
}

// Bounds include headers and every written value/style cell, including nils,
// ragged rows beyond the header width and empty styled tails. Row height alone
// does not create a used cell. Never infer the extent from non-empty text only.
func setListUsedRange(f *excelize.File, name string, cols []string, rows [][]any) error {
	maxCol, lastRow := len(cols), 1
	for i, row := range rows {
		if len(row) > 0 {
			maxCol = max(maxCol, len(row))
			lastRow = i + 2
		}
	}
	ref := "A1"
	if maxCol > 0 {
		last, err := excelize.CoordinatesToCellName(maxCol, lastRow)
		if err != nil {
			return err
		}
		if last != "A1" {
			ref += ":" + last
		}
	}
	return f.SetSheetDimension(name, ref)
}
