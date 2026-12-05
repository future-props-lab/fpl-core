package videoprovider

import "github.com/future-props-lab/fpl-core/internal/providerresult"

type InlineSink = providerresult.InlineSink
type InlineSummary = providerresult.InlineSummary
type InlineRetention = providerresult.InlineRetention
type InlineResult = providerresult.InlineResult

func (o Observation) InlineResult() (InlineResult, bool) { return o.inline, o.inlinePresent }
func (c *Client) WithInlineSink(sink InlineSink) *Client {
	copy := *c
	copy.inline = sink
	return &copy
}
func (o *Observation) setResult(value any) bool {
	if v, ok := value.(string); ok && v != "" {
		o.data.ResultURL = v
		o.data.State = "completed"
		return true
	}
	result, summary, present, err := providerresult.SelectInline(value)
	if present {
		o.data.Inline = &summary
		o.resultErr = err
		if summary.Complete {
			o.inline = result
			o.inlinePresent = true
			o.data.State = "completed"
			return true
		}
	}
	return false
}
