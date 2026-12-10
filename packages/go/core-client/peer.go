package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
)

// Peer transmits one exact request to another independently owned application.
// It hashes and rewinds the caller's private seekable body, asks Core for a
// short-lived capability, and never retries a disconnected write. The caller
// retains the input handle and must close the returned response body.
func (c *Client) Peer(ctx context.Context, request protocol.PeerGrantRequest, contentType string, body io.ReadSeeker, size int64) (*http.Response, error) {
	if body == nil || size < 0 || size > 8<<30 || strings.ContainsAny(contentType, "\r\n") {
		return nil, fmt.Errorf("交接内容或大小无效")
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	digest := sha256.New()
	written, err := io.CopyBuffer(digest, io.LimitReader(peerContextReader{ctx, body}, size+1), make([]byte, 128<<10))
	if err != nil {
		return nil, err
	}
	if written != size {
		return nil, fmt.Errorf("交接内容大小已变化")
	}
	request.BodySHA256 = hex.EncodeToString(digest.Sum(nil))
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	receipt, err := c.PeerGrant(ctx, request)
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(receipt.Endpoint)
	if err != nil || endpoint.User != nil || endpoint.Path != "/__core_peer" || endpoint.RawPath != "" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, fmt.Errorf("Core 返回的交接端点无效")
	}
	if _, err := httpguard.Origin(endpoint.Scheme + "://" + endpoint.Host); err != nil {
		return nil, fmt.Errorf("Core 返回的交接端点不是本机服务")
	}
	if receipt.Token == "" || len(receipt.Token) > 1<<20 || strings.ContainsAny(receipt.Token, "\r\n") {
		return nil, fmt.Errorf("Core 返回的交接授权无效")
	}
	// The copied client shares only a transport; it has no cookie jar, proxy,
	// redirects or process-wide authorization headers.
	transport := *c.http
	transport.Timeout = time.Hour
	outgoing, err := http.NewRequestWithContext(ctx, "POST", receipt.Endpoint, io.LimitReader(body, size))
	if err != nil {
		return nil, err
	}
	outgoing.ContentLength = size
	if size == 0 {
		outgoing.Body = http.NoBody
	}
	outgoing.Header.Set("Authorization", "Bearer "+receipt.Token)
	outgoing.Header.Set("Content-Type", contentType)
	outgoing.Header.Set("X-Core-Peer-Path", request.Path)
	response, err := transport.Do(outgoing)
	if err != nil {
		return nil, fmt.Errorf("工坊交接连接中断；请核对原请求，未自动重发")
	}
	return response, nil
}

type peerContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r peerContextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
