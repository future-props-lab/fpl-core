// Package redact removes explicitly supplied private credentials from results.
// It never reads environment variables, account stores or logs.
package redact

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func Text(text string, secrets []string) string {
	return apply(text, variants(secrets))
}
func variants(secrets []string) []string {
	variants := []string{}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		variants = append(variants, secret, url.QueryEscape(secret), url.PathEscape(secret))
		for _, encode := range []func(any) ([]byte, error){json.Marshal, jsonio.PythonJSONASCIICompact} {
			escaped, _ := encode(secret)
			if len(escaped) >= 2 {
				variants = append(variants, string(escaped[1:len(escaped)-1]))
			}
		}
	}
	slices.SortFunc(variants, func(a, b string) int { return len(b) - len(a) })
	return variants
}
func apply(text string, variants []string) string {
	for _, secret := range variants {
		text = strings.ReplaceAll(text, secret, "[REDACTED]")
	}
	return text
}
