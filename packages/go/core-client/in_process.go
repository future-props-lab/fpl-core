package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// NewInProcess retains the public SDK and provider's authorization/DTO rules,
// but invokes its handler in this process. It creates no listener, connection,
// proxy or retry. Origin is a logical identity namespace, not a dial target.
func NewInProcess(origin, application, credential string, handler http.Handler) (*Client, error) {
	if handler == nil {
		return nil, fmt.Errorf("进程内 Core 入口不可用")
	}
	c, err := New(origin, application, credential)
	if err != nil {
		return nil, err
	}
	c.CloseIdleConnections()
	c.http.Transport = &localTransport{origin: strings.TrimRight(origin, "/"), handler: handler}
	return c, nil
}

type localTransport struct {
	origin  string
	handler http.Handler
}

func (t *localTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme+"://"+request.URL.Host != t.origin || request.URL.User != nil {
		return nil, fmt.Errorf("进程内请求不能离开所属 Core 命名空间")
	}
	ctx, cancel := context.WithCancel(request.Context())
	r := request.Clone(ctx)
	r.RequestURI = r.URL.RequestURI()
	r.RemoteAddr = "127.0.0.1:0"
	r.Host = r.URL.Host
	reader, writer := io.Pipe()
	w := &localResponse{header: http.Header{}, ready: make(chan struct{}), body: writer}
	go func() {
		defer func() {
			if recover() != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = writer.CloseWithError(errors.New("进程内 Core 请求未确认完成"))
			} else {
				w.WriteHeader(http.StatusOK)
				_ = writer.Close()
			}
		}()
		t.handler.ServeHTTP(w, r)
	}()
	select {
	case <-ctx.Done():
		cancel()
		_ = reader.CloseWithError(ctx.Err())
		return nil, ctx.Err()
	case <-w.ready:
		length := int64(-1)
		if values := w.sent.Values("Content-Length"); len(values) > 0 {
			var err error
			if len(values) != 1 {
				err = errors.New("multiple content lengths")
			} else {
				length, err = strconv.ParseInt(values[0], 10, 64)
			}
			if err != nil || length < 0 {
				cancel()
				_ = reader.CloseWithError(errors.New("invalid content length"))
				return nil, fmt.Errorf("进程内响应长度无效")
			}
		}
		return &http.Response{StatusCode: w.code, Status: fmt.Sprintf("%d %s", w.code, http.StatusText(w.code)), Header: w.sent, Body: &localBody{ReadCloser: reader, cancel: cancel}, ContentLength: length, Request: request, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}, nil
	}
}

type localBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *localBody) Close() error { b.cancel(); return b.ReadCloser.Close() }

// Pipe backpressure bounds memory for originals and streamed task events.
// The provider remains responsible for serializing its response writes.
type localResponse struct {
	header http.Header
	sent   http.Header
	code   int
	ready  chan struct{}
	once   sync.Once
	body   *io.PipeWriter
}

func (w *localResponse) Header() http.Header { return w.header }
func (w *localResponse) WriteHeader(code int) {
	if code < 200 && code != http.StatusSwitchingProtocols {
		return
	}
	w.once.Do(func() { w.code = code; w.sent = w.header.Clone(); close(w.ready) })
}
func (w *localResponse) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(p)
}
func (w *localResponse) Flush() { w.WriteHeader(http.StatusOK) }
