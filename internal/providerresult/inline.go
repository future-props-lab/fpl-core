package providerresult

import (
	"context"
	"fmt"
	"io"
)

// InlineSink is bound by the owner to one task/application and private staging
// root. The stream contains one JSON-unescaped data URI, never subsequent JSON.
// Retention is not publication: response status and result selection may follow.
type InlineSink interface {
	RetainInline(context.Context, io.Reader) (InlineRetention, error)
}

type InlineSummary struct {
	RetentionID   string `json:"retention_id,omitempty"`
	DecodedSHA256 string `json:"decoded_sha256"`
	SourceSHA256  string `json:"source_sha256"`
	MIME          string `json:"mime,omitempty"`
	EncodedBytes  int64  `json:"encoded_bytes"`
	DecodedBytes  int64  `json:"decoded_bytes"`
	Complete      bool   `json:"complete"`
}

// InlineRetention implementations must contain only a private local capability.
// Summary must never return the URI, media bytes, original filename or secrets.
type InlineRetention interface{ Summary() InlineSummary }

// InlineResult cannot be reconstructed from JSON. Only the protocol's selected
// completed video result can mint it; the stager still checks its concrete
// retention, task/root binding, complete original and fresh authority.
type InlineResult struct{ retained InlineRetention }

func (InlineResult) Format(s fmt.State, _ rune) { fmt.Fprint(s, "videoprovider.InlineResult(private)") }
func (InlineResult) MarshalJSON() ([]byte, error) {
	return nil, failure("private_inline_result")
}
func (r InlineResult) Use(fn func(InlineRetention) error) error {
	if r.retained == nil || fn == nil {
		return failure("inline_result_unavailable")
	}
	return fn(r.retained)
}

type inlineValue struct {
	retention InlineRetention
	err       error
}

func IsInline(value any) bool { _, ok := value.(*inlineValue); return ok }

// SelectInline only recognizes private candidates returned by ReadObject.
// The protocol caller must first verify its actual terminal/selection contract.
func SelectInline(value any) (InlineResult, InlineSummary, bool, error) {
	v, ok := value.(*inlineValue)
	if !ok || v == nil || v.retention == nil {
		return InlineResult{}, InlineSummary{}, false, nil
	}
	summary := v.retention.Summary()
	result := InlineResult{}
	if summary.Complete {
		result = InlineResult{retained: v.retention}
	}
	return result, summary, true, v.err
}

type Error struct{ Code string }

func (e *Error) Error() string  { return "provider result: " + e.Code }
func failure(code string) error { return &Error{Code: code} }
func contains(value string, options ...string) bool {
	for _, o := range options {
		if value == o {
			return true
		}
	}
	return false
}
