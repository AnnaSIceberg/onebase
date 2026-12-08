package metadata

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanSingleLine удаляет невидимые разделители коротких реквизитов.
// Обычный пробел внутри строки сохраняется, например в формате телефона.
func CleanSingleLine(value string) string {
	if !utf8.ValidString(value) {
		return value
	}
	value = strings.Map(func(r rune) rune {
		if r != ' ' && unicode.IsSpace(r) {
			return -1
		}
		switch r {
		case 0, '\u00ad', '\u061c', '\u180e', '\u200b', '\u200c', '\u200d',
			'\u200e', '\u200f', '\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
			'\u2060', '\u2066', '\u2067', '\u2068', '\u2069', '\ufeff':
			return -1
		}
		return r
	}, value)
	return strings.TrimSpace(value)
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
