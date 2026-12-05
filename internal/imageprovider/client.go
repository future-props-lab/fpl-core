package imageprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type Client struct {
	endpoint string
	http     *http.Client
	inline   providerresult.InlineSink
}

func NewClient(baseURL string, transport http.RoundTripper) (*Client, error) {
	if transport == nil {
		return nil, failure("transport_required", false)
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	u, e := url.Parse(baseURL)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return nil, failure("invalid_endpoint", false)
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
			return nil, failure("invalid_endpoint", false)
		}
	}
	// Source appends text after normalization (including existing query/fragment).
	endpoint := baseURL + "/images/generations"
	if _, e = http.NewRequest(http.MethodPost, endpoint, nil); e != nil {
		return nil, failure("invalid_endpoint", false)
	}
	return &Client{endpoint: endpoint, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (*Client) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "imageprovider.Client(private)") }
func (*Client) MarshalJSON() ([]byte, error) { return nil, failure("private_client", false) }
func (c *Client) WithInlineSink(sink providerresult.InlineSink) *Client {
	copy := *c
	copy.inline = sink
	return &copy
}

// Submit performs exactly one synchronous POST. No task ID, poll endpoint,
// remote cancellation, cost or retry is invented for the native image response.
func (c *Client) Submit(ctx context.Context, a Access, p Prepared, refs []Reference) (Observation, error) {
	o := Observation{data: observationData{State: "unknown"}}
	prefix, length, e := wireParts(p, refs)
	if e != nil {
		return o, e
	}
	if e = authorize(ctx, a); e != nil {
		return o, e
	}
	files := make([]io.ReadCloser, 0, len(refs))
	filesClosed := false
	closeFiles := func() error {
		if filesClosed {
			return nil
		}
		filesClosed = true
		var first error
		for _, f := range files {
			if err := f.Close(); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	defer closeFiles()
	for _, ref := range refs {
		if e = authorize(ctx, a); e != nil {
			return o, e
		}
		f, openErr := ref.open(ctx)
		if openErr != nil || f == nil {
			if f != nil {
				f.Close()
			}
			return o, failure("reference_unavailable", false)
		}
		files = append(files, f)
		if e = authorize(ctx, a); e != nil {
			return o, e
		}
	}
	key, e := a.ResolveCredential(ctx)
	if e != nil {
		return o, failure("credential_unavailable", false)
	}
	if e = authorize(ctx, a); e != nil {
		return o, e
	}
	ctx, cancel, timer := providerresult.IOContext(ctx, 300*time.Second)
	defer cancel()
	body, bodyDone := streamBody(ctx, a, prefix, refs, files)
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, providerresult.ProtectUpload(body, timer, 300*time.Second))
	if e != nil {
		body.Close()
		closeFiles()
		<-bodyDone
		return o, failure("invalid_request", false)
	}
	req.ContentLength = length
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	key = ""
	response, requestErr := c.http.Do(req)
	timer.Stop()
	bodyCloseErr := body.Close()
	fileCloseErr := closeFiles()
	streamErr := <-bodyDone
	if requestErr != nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		return o, failure("transport_unconfirmed", true)
	}
	if response == nil || response.Body == nil {
		return o, failure("response_unconfirmed", true)
	}
	response.Body = providerresult.ProtectReads(response.Body, timer, 300*time.Second)
	o.data.HTTPStatus = response.StatusCode
	// Error responses have no media authority. Source calls response.json()
	// before is_error, including scalar/array/null JSON roots. Read only a bounded
	// metadata body here; never pass it to InlineSink or retain its text.
	var parsed map[string]any
	var parseErr error
	if response.StatusCode >= 400 {
		parseErr = readRejectionJSON(response.Body)
	} else {
		parsed, parseErr = providerresult.ReadObject(ctx, response.Body, c.inline, "data")
	}
	closeErr := response.Body.Close()
	confirmedRejection := response.StatusCode >= 400 && response.StatusCode < 600 && parseErr == nil && closeErr == nil && streamErr == nil && bodyCloseErr == nil && fileCloseErr == nil
	if confirmedRejection {
		o.data.State = "failed"
	}
	if response.StatusCode < 400 {
		items, ok := parsed["data"].([]any)
		if ok && len(items) == 1 {
			item, _ := items[0].(map[string]any)
			value := item["url"]
			result, summary, present, retainErr := providerresult.SelectInline(value)
			if present {
				o.data.Inline = &summary
				if summary.Complete {
					o.inline = result
					o.hasInline = true
					o.data.State = "completed"
				}
				if retainErr != nil && parseErr == nil {
					parseErr = retainErr
				}
			}
			if value, ok := value.(string); ok && value != "" && len(value) <= 16384 && !strings.HasPrefix(value, "data:") {
				o.data.ResultURL = value
				o.data.State = "completed"
			}
		}
	}
	if authorize(ctx, a) != nil {
		return o, &Fault{Code: "authorization_revoked", Attempted: true, Uncertain: !confirmedRejection}
	}
	if confirmedRejection {
		return o, &Fault{Code: "http_rejected", Attempted: true, Uncertain: false}
	}
	if response.StatusCode >= 400 {
		return o, failure("http_unconfirmed", true)
	}
	if streamErr != nil || closeErr != nil || parseErr != nil || bodyCloseErr != nil || fileCloseErr != nil {
		return o, failure("response_unconfirmed", true)
	}
	if !o.HasResultURL() {
		return o, failure("result_unconfirmed", true)
	}
	return o, nil
}

// Keep the existing 2 MiB non-media metadata budget and strict JSON syntax.
// A valid error body is evidence of the status only: its content is discarded.
func readRejectionJSON(body io.Reader) error {
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || !json.Valid(raw) {
		return failure("response_unconfirmed", true)
	}
	return nil
}
