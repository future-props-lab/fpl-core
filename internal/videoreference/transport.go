package videoreference

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// NewTransport uses the Source 15s connect/TLS and 300s per-I/O timeouts without
// inheriting ambient proxies. It deliberately does not impose public-DNS-only
// result-download rules on an explicitly configured upload service.
func NewTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	return &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 64 << 10, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 300 * time.Second, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		c, e := dialer.DialContext(ctx, network, address)
		if e != nil {
			return nil, e
		}
		return &deadlineConnection{Conn: c}, nil
	}}
}

type deadlineConnection struct{ net.Conn }

func (c *deadlineConnection) Read(p []byte) (int, error) {
	if e := c.Conn.SetReadDeadline(time.Now().Add(300 * time.Second)); e != nil {
		return 0, e
	}
	return c.Conn.Read(p)
}
func (c *deadlineConnection) Write(p []byte) (int, error) {
	if e := c.Conn.SetWriteDeadline(time.Now().Add(300 * time.Second)); e != nil {
		return 0, e
	}
	return c.Conn.Write(p)
}
func readResponse(response *http.Response) ([]byte, bool, error) {
	var reader io.Reader = response.Body
	var decoder io.ReadCloser
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))) {
	case "", "identity":
	case "gzip":
		r, e := gzip.NewReader(response.Body)
		if e != nil {
			response.Body.Close()
			return nil, false, fail("upload_response_interrupted", true, true)
		}
		decoder = r
		reader = r
	case "deflate":
		buffered := bufio.NewReader(response.Body)
		head, e := buffered.Peek(2)
		if e != nil {
			response.Body.Close()
			return nil, false, fail("upload_response_interrupted", true, true)
		}
		if head[0]&0x0f == 8 && (int(head[0])*256+int(head[1]))%31 == 0 {
			r, e := zlib.NewReader(buffered)
			if e != nil {
				response.Body.Close()
				return nil, false, fail("upload_response_interrupted", true, true)
			}
			decoder = r
			reader = r
		} else {
			decoder = flate.NewReader(buffered)
			reader = decoder
		}
	default:
		response.Body.Close()
		return nil, false, fail("upload_response_encoding", true, true)
	}
	raw, readErr := io.ReadAll(io.LimitReader(reader, MaxResponseBytes+1))
	var decodeErr error
	if decoder != nil {
		decodeErr = decoder.Close()
	}
	closeErr := response.Body.Close()
	if len(raw) > MaxResponseBytes {
		return nil, false, fail("upload_response_limit", true, true)
	}
	if readErr != nil || decodeErr != nil || closeErr != nil {
		return raw, false, fail("upload_response_interrupted", true, true)
	}
	return raw, true, nil
}
