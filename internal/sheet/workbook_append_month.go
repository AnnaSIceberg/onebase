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

func sheetDateSpan(f *excelize.File, name string) (workbookDateSpan, error) {
	var existing workbookDateSpan
	rows, err := f.Rows(name)
	if err != nil {
		return existing, err
	}
	defer rows.Close()
	if !rows.Next() {
		return existing, rows.Error()
	}
	headers, err := rows.Columns()
	if err != nil {
		return existing, err
	}
	for col := 2; col < len(headers); col++ {
		existing.include(headers[col])
	}
	return existing, nil
}

func appendMonthAnchor(f *excelize.File, names []string, target string, incoming workbookDateSpan) (string, error) {
	var anchor string
	var anchorDate time.Time
	lastMonth := time.Date(incoming.last.Year(), incoming.last.Month(), 1, 0, 0, 0, 0, time.UTC)
	for _, name := range names {
		existing, err := sheetDateSpan(f, name)
		if err != nil {
			return "", err
		}
		if existing.first.IsZero() {
			continue
		}
		if name == target {
			if existing.first.Before(incoming.first) || existing.last.After(incoming.last) {
				return "", fmt.Errorf("лист %q уже содержит дни %s–%s, а данные дописывания покрывают %s–%s. Книга сохранена без изменений",
					name, existing.first.Format(appendMonthDateFormat), existing.last.Format(appendMonthDateFormat),
					incoming.first.Format(appendMonthDateFormat), incoming.last.Format(appendMonthDateFormat))
			}
			continue
		}
		// Updating an earlier month would recalculate the year from only a
		// prefix of the existing months even when the target daily tab is full.
		if existing.first.Year() != existing.last.Year() || existing.first.Month() != existing.last.Month() {
			continue
		}
		month := time.Date(existing.first.Year(), existing.first.Month(), 1, 0, 0, 0, 0, time.UTC)
		if month.After(lastMonth) {
			return "", fmt.Errorf("книга уже содержит более поздний месяц %s (лист %q). Дописывайте последний месяц книги. Книга сохранена без изменений",
				existing.first.Format("01.2006"), name)
		}
		if month.Before(lastMonth) && (anchorDate.IsZero() || month.After(anchorDate)) {
			anchor, anchorDate = name, month
		}
	}
	return anchor, nil
}
