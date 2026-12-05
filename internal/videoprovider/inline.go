package videoprovider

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
	return nil, fault("private_inline_result", false, false)
}
func (r InlineResult) Use(fn func(InlineRetention) error) error {
	if r.retained == nil || fn == nil {
		return fault("inline_result_unavailable", false, false)
	}
	return fn(r.retained)
}
func (o Observation) InlineResult() (InlineResult, bool) { return o.inline, o.inline.retained != nil }
func (c *Client) WithInlineSink(sink InlineSink) *Client {
	copy := *c
	copy.inline = sink
	return &copy
}

type inlineValue struct {
	retention InlineRetention
	err       error
}

func (o *Observation) setResult(value any) bool {
	switch v := value.(type) {
	case string:
		if v != "" {
			o.data.ResultURL = v
			o.data.State = "completed"
			return true
		}
	case *inlineValue:
		if v != nil && v.retention != nil {
			summary := v.retention.Summary()
			o.data.Inline = &summary
			o.resultErr = v.err
			if summary.Complete {
				o.inline = InlineResult{retained: v.retention}
				o.data.State = "completed"
				return true
			}
		}
	}
	return false
}
