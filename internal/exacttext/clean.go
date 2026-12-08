// Package exacttext normalizes text stored as an exact-match key.
package exacttext

import (
	"strings"
	"unicode"
)

// Clean removes invisible separators and formatting characters and trims space
// at both ends. Ordinary spaces within a key, punctuation and case are retained.
func Clean(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		case r != ' ' && unicode.IsSpace(r):
			return -1
		default:
			return r
		}
	}, text)
	return strings.TrimSpace(text)
}
