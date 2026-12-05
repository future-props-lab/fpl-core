package httpendpoint

import (
	"net"
	"net/http"
	"time"
)

// NewTransport gives each operation its own pool. No ambient proxy, stale
// connection replay, HTTP/2 push or unbounded response headers are inherited.
func NewTransport(timeout time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: min(10*time.Second, timeout)}).DialContext,
		TLSHandshakeTimeout:    min(10*time.Second, timeout),
		ResponseHeaderTimeout:  timeout,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
}
