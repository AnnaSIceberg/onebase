package excel

import (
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

// sheet копит первую ошибку excelize, чтобы заполнение листа не превратилось в
// лестницу проверок после каждой ячейки.
//
// Ошибка здесь не косметическая: не записанная ячейка в выгрузке неотличима от
// пустого значения в данных. Пользователь открывает .xlsx, видит пробел в
// колонке «Сумма» и считает, что суммы нет, — а она просто не записалась.
// Поэтому первая же ошибка доходит до вызывающего, и файл не отдаётся.
type sheet struct {
	f    *excelize.File
	name string
	err  error
}

func (s *sheet) setCell(cell string, v any) {
	if s.err != nil {
		return
	}
	s.err = s.f.SetCellValue(s.name, cell, v)
}

func (s *sheet) setStyle(cell string, styleID int) {
	if s.err != nil {
		return
	}
	s.err = s.f.SetCellStyle(s.name, cell, cell, styleID)
}

func (s *sheet) setRowHeight(row int, h float64) {
	if s.err != nil {
		return
	}
	s.err = s.f.SetRowHeight(s.name, row, h)
}

func (s *sheet) setColWidth(col string, w float64) {
	if s.err != nil {
		return
	}
	s.err = s.f.SetColWidth(s.name, col, col, w)
}

func (s *sheet) setPanes(p *excelize.Panes) {
	if s.err != nil {
		return
	}
	s.err = s.f.SetPanes(s.name, p)
}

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
	ColumnAlignment map[int]string
	WrapText        bool
	KeepWords       bool
}

func ExportListWithRowStyles(cols []string, rows [][]any, rowStyles []RowStyle, presentation ...ListPresentation) ([]byte, error) {
	var layout ListPresentation
	if len(presentation) > 0 {
		layout = presentation[0]
	}
	f := excelize.NewFile()
	defer closeBook(f)

	name := "Лист1"
	if err := f.SetSheetName("Sheet1", name); err != nil {
		return nil, err
	}
	if err := setListUsedRange(f, name, cols, rows); err != nil {
		return nil, err
	}
	sh := &sheet{f: f, name: name}

	boldStyle, cellStyle, numStyle := listStyles(f)
	styled := make(map[string]int)
	rowStyleID := func(base int, row RowStyle, align string) (int, error) {
		if row.Background != "" && !rowColorRE.MatchString(row.Background) {
			return 0, fmt.Errorf("invalid row background color: expected #RRGGBB")
		}
		key := fmt.Sprintf("%d/%s/%t/%s", base, row.Background, row.Bold, align)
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

	headerStyle := boldStyle
	if layout.KeepWords {
		var err error
		headerStyle, err = rowStyleID(boldStyle, RowStyle{}, "")
		if err != nil {
			return nil, err
		}
	}
	// Header row
	for ci, col := range cols {
		cell, _ := excelize.CoordinatesToCellName(ci+1, 1)
		sh.setCell(cell, col)
		sh.setStyle(cell, headerStyle)
	}
	if !layout.KeepWords {
		sh.setRowHeight(1, 22)
	}

	// Freeze header row
	sh.setPanes(&excelize.Panes{
		Freeze:      true,
		Split:       false,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	})

	// Data rows
	for ri, row := range rows {
		rowIdx := ri + 2
		for ci, val := range row {
			cell, _ := excelize.CoordinatesToCellName(ci+1, rowIdx)
			baseStyle := cellStyle
			switch v := val.(type) {
			case time.Time:
				sh.setCell(cell, v.Format("02.01.2006"))
				sh.setStyle(cell, cellStyle)
			case float64, float32, int, int32, int64, uint, uint32, uint64:
				baseStyle = numStyle
				sh.setCell(cell, v)
				sh.setStyle(cell, numStyle)
			case nil:
				sh.setCell(cell, "")
				sh.setStyle(cell, cellStyle)
			default:
				sh.setCell(cell, fmt.Sprint(format1c.DisplayValue(v)))
				sh.setStyle(cell, cellStyle)
			}
			var rowStyle RowStyle
			if ri < len(rowStyles) {
				rowStyle = rowStyles[ri]
			}
			if align := layout.ColumnAlignment[ci]; align != "" || rowStyle.Background != "" || rowStyle.Bold || layout.WrapText {
				id, err := rowStyleID(baseStyle, rowStyle, align)
				if err != nil {
					return nil, err
				}
				sh.setStyle(cell, id)
			}
		}
		if !layout.WrapText {
			sh.setRowHeight(rowIdx, 18)
		}
	}

	for ci, col := range cols {
		colLetter, _ := excelize.ColumnNumberToName(ci + 1)
		if layout.KeepWords {
			sh.setColWidth(colLetter, reportListColumnWidth(col, rows, ci))
			continue
		}
		maxLen := len(col)
		for _, row := range rows {
			if ci < len(row) {
				s := fmt.Sprint(format1c.DisplayValue(row[ci]))
				if len(s) > maxLen {
					maxLen = len(s)
				}
			}
		}
		w := float64(maxLen) * 1.1
		if w < 8 {
			w = 8
		}
		if w > 40 {
			w = 40
		}
		sh.setColWidth(colLetter, w)
	}

	if sh.err != nil {
		return nil, sh.err
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
	f := excelize.NewFile()
	defer closeBook(f)

	sheetName := "Лист1"
	if err := f.SetSheetName("Sheet1", sheetName); err != nil {
		return err
	}
	// StreamWriter serializes worksheet metadata at construction, before rows.
	if err := setListUsedRange(f, sheetName, cols, rows); err != nil {
		return err
	}
	boldStyle, cellStyle, numStyle := listStyles(f)

	sw, err := f.NewStreamWriter(sheetName)
	if err != nil {
		return err
	}

	// Column widths must be set before any row is written in stream mode.
	for ci := range cols {
		maxLen := len(cols[ci])
		for _, row := range rows {
			if ci < len(row) {
				if s := fmt.Sprint(format1c.DisplayValue(row[ci])); len(s) > maxLen {
					maxLen = len(s)
				}
			}
		}
		width := float64(maxLen) * 1.1
		if width < 8 {
			width = 8
		}
		if width > 40 {
			width = 40
		}
		if err := sw.SetColWidth(ci+1, ci+1, width); err != nil {
			return err
		}
	}

	// Freeze the header row.
	if err := sw.SetPanes(&excelize.Panes{
		Freeze: true, Split: false, YSplit: 1,
		TopLeftCell: "A2", ActivePane: "bottomLeft",
	}); err != nil {
		return err
	}

	// Header row.
	header := make([]any, len(cols))
	for ci, col := range cols {
		header[ci] = excelize.Cell{StyleID: boldStyle, Value: col}
	}
	if err := sw.SetRow("A1", header, excelize.RowOpts{Height: 22}); err != nil {
		return err
	}

	// Data rows.
	for ri, row := range rows {
		cells := make([]any, len(row))
		for ci, val := range row {
			switch v := val.(type) {
			case time.Time:
				cells[ci] = excelize.Cell{StyleID: cellStyle, Value: v.Format("02.01.2006")}
			case float64, float32, int, int32, int64, uint, uint32, uint64:
				cells[ci] = excelize.Cell{StyleID: numStyle, Value: v}
			case nil:
				cells[ci] = excelize.Cell{StyleID: cellStyle, Value: ""}
			default:
				cells[ci] = excelize.Cell{StyleID: cellStyle, Value: fmt.Sprint(format1c.DisplayValue(v))}
			}
		}
		cellRef, _ := excelize.CoordinatesToCellName(1, ri+2)
		if err := sw.SetRow(cellRef, cells, excelize.RowOpts{Height: 18}); err != nil {
			return err
		}
	}

	if err := sw.Flush(); err != nil {
		return err
	}
	return f.Write(w)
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
