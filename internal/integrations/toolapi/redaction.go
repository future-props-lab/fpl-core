package toolapi

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-kit/jsonio"
	"golang.org/x/text/encoding/unicode"
)

func preview(payload []byte, secrets []string, sensitive bool) string {
	if sensitive {
		return "敏感结果已隐藏"
	}
	text := string(payload)
	variants := []string{}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		variants = append(variants, secret, url.QueryEscape(secret), url.PathEscape(secret))
		escaped, _ := json.Marshal(secret)
		if len(escaped) >= 2 {
			variants = append(variants, string(escaped[1:len(escaped)-1]))
		}
		ascii, _ := jsonio.PythonJSONASCIICompact(secret)
		if len(ascii) >= 2 {
			variants = append(variants, string(ascii[1:len(ascii)-1]))
		}
	}
	slices.SortFunc(variants, func(a, b string) int { return len(b) - len(a) })
	for _, secret := range variants {
		text = strings.ReplaceAll(text, secret, "[REDACTED]")
	}
	// Redact before clipping, including a secret straddling the preview boundary.
	if len(text) > PreviewLimit {
		text = text[:PreviewLimit]
	}
	text, _ = unicode.UTF8.NewDecoder().String(text)
	return text
}
