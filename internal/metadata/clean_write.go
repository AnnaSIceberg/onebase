package metadata

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanSingleLine удаляет пробелы и невидимые символы по краям реквизита.
func CleanSingleLine(value string) string {
	if !utf8.ValidString(value) {
		return value
	}
	return strings.TrimFunc(value, IsInvisibleWriteRune)
}

// IsInvisibleWriteRune describes the characters stripped at the ends of write values.
func IsInvisibleWriteRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case 0, '\u00ad', '\u061c', '\u180e', '\u200b', '\u200c', '\u200d',
		'\u200e', '\u200f', '\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
		'\u2060', '\u2066', '\u2067', '\u2068', '\u2069', '\ufeff':
		return true
	}
	return false
}

func (f Field) CleanWriteValue(value any) any {
	if f.CleanInvisible && f.Type == FieldTypeString {
		if text, ok := value.(string); ok {
			return CleanSingleLine(text)
		}
	}
	return value
}

func cleanWriteFields(fields []Field, values map[string]any) {
	for _, field := range fields {
		if !field.CleanInvisible {
			continue
		}
		if value, ok := values[field.Name]; ok {
			values[field.Name] = field.CleanWriteValue(value)
			continue
		}
		for key, value := range values {
			if strings.EqualFold(key, field.Name) {
				values[key] = field.CleanWriteValue(value)
			}
		}
	}
}

// CleanObjectWriteValues применяет правила и к шапке, и к переданным
// табличным частям. Отсутствующие реквизиты частичной записи сохраняются.
func (e *Entity) CleanObjectWriteValues(values map[string]any, rows map[string][]map[string]any) {
	cleanWriteFields(e.Fields, values)
	for _, tp := range e.TableParts {
		for _, row := range rows[tp.Name] {
			cleanWriteFields(tp.Fields, row)
		}
	}
}
