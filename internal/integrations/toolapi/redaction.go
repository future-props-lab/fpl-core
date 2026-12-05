package toolapi

import (
	"github.com/future-props-lab/fpl-core/internal/integrations/redact"
	"golang.org/x/text/encoding/unicode"
)

func preview(payload []byte, secrets []string, sensitive bool) string {
	if sensitive {
		return "敏感结果已隐藏"
	}
	text := redact.Text(string(payload), secrets)
	// Redact before clipping, including a secret straddling the preview boundary.
	if len(text) > PreviewLimit {
		text = text[:PreviewLimit]
	}
	text, _ = unicode.UTF8.NewDecoder().String(text)
	return text
}
