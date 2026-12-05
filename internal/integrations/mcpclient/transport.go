package mcpclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/integrations/httpendpoint"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errFrameLimit = errors.New("MCP 响应超过限制")

func connectTransport(ctx context.Context, config Configuration, capture *wireCapture) (mcp.Transport, func() error, error) {
	if config.Transport == "stdio" {
		session, err := process.StartDuplex(ctx, process.DuplexOptions{Executable: config.Executable, Args: config.Arguments, Dir: config.Directory, Env: config.Environment})
		if err != nil {
			return nil, nil, err
		}
		reader := &observedReader{ReadCloser: session.Stdout(), frames: jsonFrames{emit: capture.response}}
		writer := &observedWriter{WriteCloser: session.Stdin(), frames: jsonFrames{emit: capture.request}}
		return &mcp.IOTransport{Reader: reader, Writer: writer, MaxLineLength: FrameLimit}, session.Close, nil
	}
	if config.Transport != "streamable_http" {
		return nil, nil, errors.New("MCP 传输不可用")
	}
	endpoint, err := httpendpoint.Normalize(config.URL)
	if err != nil {
		return nil, nil, err
	}
	transport := httpendpoint.NewTransport(config.Timeout)
	headers := config.Headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	if config.Bearer != "" {
		headers.Set("Authorization", "Bearer "+config.Bearer)
	}
	client := &http.Client{Transport: headerTransport{transport, headers, capture}, Timeout: config.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true, MaxEventSize: FrameLimit}, func() error { transport.CloseIdleConnections(); return nil }, nil
}

type headerTransport struct {
	base    http.RoundTripper
	headers http.Header
	capture *wireCapture
}

func (t headerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	if request.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(request.Body, FrameLimit+1))
		request.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(raw) > FrameLimit {
			return nil, errFrameLimit
		}
		t.capture.request(raw)
		request.Body = io.NopCloser(bytes.NewReader(raw))
		request.GetBody = nil
	}
	// Match client-default header semantics: protocol-specific per-request
	// fields such as session ID and Accept win over saved defaults.
	for key, values := range t.headers {
		if _, exists := request.Header[http.CanonicalHeaderKey(key)]; !exists {
			request.Header[http.CanonicalHeaderKey(key)] = append([]string(nil), values...)
		}
	}
	response, err := t.base.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	observed := &observedReader{ReadCloser: &frameBody{ReadCloser: response.Body, remaining: FrameLimit}, frames: jsonFrames{emit: t.capture.response}}
	if strings.EqualFold(strings.TrimSpace(strings.SplitN(response.Header.Get("Content-Type"), ";", 2)[0]), "text/event-stream") {
		observed.events = &sseFrames{emit: t.capture.response}
	}
	response.Body = observed
	return response, nil
}

type frameBody struct {
	io.ReadCloser
	remaining int
}

func (b *frameBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.remaining == 0 {
		var one [1]byte
		n, err := b.ReadCloser.Read(one[:])
		if n > 0 {
			return 0, errFrameLimit
		}
		return 0, err
	}
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= n
	return n, err
}
