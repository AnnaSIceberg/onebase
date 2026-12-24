package format1c

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// ReportNumber recognizes typed numbers only. A text code may look like an amount.
func ReportNumber(v any) bool {
	switch v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, decimal.Decimal:
		return true
	}
	return false
}

// GroupReportDigits groups an already rendered number without changing its
// sign, decimal scale or percent suffix. Leave custom labels and exponents alone.
func GroupReportDigits(text string) string {
	s := strings.TrimSuffix(text, "%")
	sign := ""
	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		sign, s = s[:1], s[1:]
	}
	n := len(s)
	if i := strings.IndexAny(s, ".,"); i >= 0 {
		n = i
	}
	if n <= 3 {
		return text
	}
	for i := range len(s) {
		if i != n && (s[i] < '0' || s[i] > '9') {
			return text
		}
	}
	var b strings.Builder
	b.WriteString(sign)
	for i := range n {
		if i > 0 && (n-i)%3 == 0 {
			b.WriteRune('\u00a0')
		}
		b.WriteByte(s[i])
	}
	b.WriteString(text[len(sign)+n:])
	return b.String()
}

// ReportDecimal avoids scientific notation for large floating-point amounts.
func ReportDecimal(v any) string {
	switch n := v.(type) {
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(n), 'f', -1, 32)
	}
	return fmt.Sprint(v)
}

// ReportExcelMask keeps numeric cells numeric. Excel localizes the group separator.
func ReportExcelMask(v any) string {
	switch x := v.(type) {
	case float64, float32, decimal.Decimal:
		if strings.Contains(ReportDecimal(x), ".") {
			return "#,##0.###############"
		}
	}
	return "#,##0"
}
