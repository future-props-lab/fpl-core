// Package textutil preserves text comparisons and whitespace used by existing FPL documents.
package textutil

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

func Fold(value string) string { return cases.Fold().String(value) }

// Lower preserves full Unicode lowercase mappings and contextual Greek sigma
// used by existing search snippets; it intentionally differs from casefold.
func Lower(value string) string { return cases.Lower(language.Und).String(value) }

// Trim includes the historical Python whitespace control characters U+001C–001F.
func Trim(value string) string {
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) })
}
