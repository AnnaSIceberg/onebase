package sheet

import (
	"fmt"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

const appendMonthDateFormat = "02.01.06"

type workbookDateSpan struct {
	first time.Time
	last  time.Time
}

func (s *workbookDateSpan) include(header string) {
	day, err := time.Parse(appendMonthDateFormat, strings.TrimSpace(header))
	if err != nil {
		return
	}
	if s.first.IsZero() || day.Before(s.first) {
		s.first = day
	}
	if s.last.IsZero() || day.After(s.last) {
		s.last = day
	}
}

// AddAppendMonthSheet declares that a replacement covers a full range of the
// days already present on this monthly tab.
func (b *Workbook) AddAppendMonthSheet(name string, doc *Document) error {
	if doc == nil {
		return fmt.Errorf("XLSX sheet requires a tabular document")
	}
	var coverage workbookDateSpan
	_, lastCol := doc.ContentBounds()
	for col := 3; col <= lastCol+1; col++ {
		coverage.include(summaryCellText(doc, 1, col))
	}
	if coverage.first.IsZero() || coverage.first.Year() != coverage.last.Year() || coverage.first.Month() != coverage.last.Month() {
		return fmt.Errorf("на листе %q ожидаются даты одного месяца", name)
	}
	if err := b.AddSheet(name, doc); err != nil {
		return err
	}
	b.sheets[len(b.sheets)-1].month = &coverage
	return nil
}

func checkAppendMonthCoverage(f *excelize.File, name string, incoming workbookDateSpan) error {
	rows, err := f.Rows(name)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Error()
	}
	headers, err := rows.Columns()
	if err != nil {
		return err
	}
	var existing workbookDateSpan
	for col := 2; col < len(headers); col++ {
		existing.include(headers[col])
	}
	if existing.first.IsZero() {
		return nil
	}
	if existing.first.Before(incoming.first) || existing.last.After(incoming.last) {
		return fmt.Errorf("лист %q уже содержит дни %s–%s, а данные дописывания покрывают %s–%s. Книга сохранена без изменений",
			name, existing.first.Format(appendMonthDateFormat), existing.last.Format(appendMonthDateFormat),
			incoming.first.Format(appendMonthDateFormat), incoming.last.Format(appendMonthDateFormat))
	}
	return nil
}
