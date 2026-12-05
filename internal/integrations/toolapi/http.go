package toolapi

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations/httpendpoint"
)

const ResponseLimit = 1 << 20
const PreviewLimit = 32 << 10

// HTTPRequest is private execution input. Never serialize it into public task
// history: URL, headers, body and redaction values can contain credentials.
type HTTPRequest struct {
	Method          string
	URL             string
	Headers         http.Header
	Body            []byte
	Secrets         []string
	SensitiveResult bool
}

// Observation distinguishes a confirmed response from possible remote effects.
// Complete=false after dispatch is unknown, even if a status/partial text exists.
// A controller persists this observation before acknowledging any task outcome.
type Observation struct {
	Dispatched  bool
	Complete    bool
	StatusCode  int
	ContentType string
	Preview     string
	ErrorCode   string
}

// HTTPInvoker is replaceable without exposing accounts, SQL or task handles.
type HTTPInvoker interface {
	Invoke(context.Context, HTTPRequest, func(context.Context) error) (Observation, error)
}

// HTTP creates a fresh, single-use connection pool for each invocation. It does
// not inherit proxies, follow redirects, reuse a stale connection or retry work.
type HTTP struct{}

func (HTTP) Invoke(ctx context.Context, input HTTPRequest, authorize func(context.Context) error) (Observation, error) {
	var out Observation
	endpoint, err := httpendpoint.Normalize(input.URL)
	if err != nil {
		out.ErrorCode = "invalid_endpoint"
		return out, nil
	}
	if endpoint == "https://core.invalid/demo" || strings.HasPrefix(endpoint, "https://core.invalid/demo/") {
		out.ErrorCode = "demo_tools_unavailable"
		return out, nil
	}
	switch input.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
	default:
		out.ErrorCode = "invalid_method"
		return out, nil
	}
	if len(input.Body) > 8<<20 {
		out.ErrorCode = "request_too_large"
		return out, nil
	}
	// Freeze all caller-owned buffers before asynchronous HTTP callbacks run.
	headers := input.Headers.Clone()
	secrets := append([]string(nil), input.Secrets...)
	body := bytes.Clone(input.Body)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, input.Method, endpoint, bytes.NewReader(body))
	if err != nil {
		out.ErrorCode = "invalid_request"
		return out, nil
	}
	request.Header = headers
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	if request.Header.Get("Accept") == "" {
		request.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.1")
	}
	request.Header.Del("Proxy-Authorization")
	request.GetBody = nil
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  30 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var dispatched atomic.Bool
	trace := &httptrace.ClientTrace{
		// The trace can precede an unsuccessful socket write: treating that
		// as unknown is safer than claiming the request was never issued.
		WroteHeaderField: func(string, []string) { dispatched.Store(true) },
		WroteRequest:     func(httptrace.WroteRequestInfo) { dispatched.Store(true) },
	}
	request = request.WithContext(httptrace.WithClientTrace(ctx, trace))
	if authorize == nil {
		out.ErrorCode = "authorization_required"
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if err := authorize(ctx); err != nil {
		return out, err
	}
	response, err := client.Do(request)
	out.Dispatched = dispatched.Load()
	if err != nil {
		out.ErrorCode = "transport_error"
		if ctx.Err() != nil {
			out.ErrorCode = "cancelled_or_timeout"
		}
		// net/http errors can embed a private URL. Never return that error.
		return out, nil
	}
	defer response.Body.Close()
	out.Dispatched = true
	out.StatusCode = response.StatusCode
	out.ContentType = preview([]byte(strings.SplitN(response.Header.Get("Content-Type"), ";", 2)[0]), secrets, false)
	payload, readErr := io.ReadAll(io.LimitReader(response.Body, ResponseLimit+1))
	out.Preview = preview(payload, secrets, input.SensitiveResult)
	if len(payload) > ResponseLimit {
		out.ErrorCode = "response_too_large"
	} else if readErr != nil {
		out.ErrorCode = "response_incomplete"
	} else {
		out.Complete = true
	}
	// Even a fully received result is not permission to expose it after revoke.
	if err := authorize(ctx); err != nil {
		return out, err
	}
	return out, nil
}
