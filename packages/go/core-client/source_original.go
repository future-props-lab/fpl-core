package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

func (c *Client) sourceOriginalRequest(ctx context.Context, session, asset string, content bool) (*http.Response, error) {
	id, err := uuid.Parse(asset)
	if err != nil || id.String() != asset || session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") {
		return nil, fmt.Errorf("迁入原件请求无效")
	}
	path := "/v1/applications/" + c.application + "/source-originals/" + asset
	if content {
		path += "/content"
	}
	r, err := http.NewRequestWithContext(ctx, "GET", c.origin+path, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.credential)
	r.Header.Set("X-FPL-User-Session", session)
	transport := *c.http
	transport.Timeout = 10 * time.Minute
	response, err := transport.Do(r)
	if err != nil {
		return nil, fmt.Errorf("迁入原件传输中断，未自动重试: %w", err)
	}
	if response.StatusCode != 200 {
		defer response.Body.Close()
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "迁入原件读取失败"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return nil, &problem
	}
	return response, nil
}

// SourceOriginal reads a verified historical baseline without creating grants.
func (c *Client) SourceOriginal(ctx context.Context, session, asset string, maxBytes int64) (protocol.SourceOriginal, error) {
	var result protocol.SourceOriginal
	response, err := c.sourceOriginalRequest(ctx, session, asset, false)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		return protocol.SourceOriginal{}, fmt.Errorf("迁入原件元信息超限或传输中断")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&result); err != nil {
		return protocol.SourceOriginal{}, fmt.Errorf("迁入原件元信息无效")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF || result.Validate(c.application, asset, maxBytes) != nil {
		return protocol.SourceOriginal{}, fmt.Errorf("迁入原件元信息绑定无效")
	}
	return result, nil
}

// CopySourceOriginal does not retry. The destination is provisional until nil
// is returned: callers must discard/retain privately all bytes on any error.
func (c *Client) CopySourceOriginal(ctx context.Context, session string, expected protocol.SourceOriginal, maxBytes int64, dst io.Writer) error {
	if dst == nil || expected.Validate(c.application, expected.AssetID, maxBytes) != nil {
		return fmt.Errorf("迁入原件复制参数无效")
	}
	before, err := c.SourceOriginal(ctx, session, expected.AssetID, maxBytes)
	if err != nil {
		return err
	}
	if before != expected {
		return fmt.Errorf("迁入原件元信息已变化")
	}
	return c.copySourceOriginalBytes(ctx, session, expected, maxBytes, dst)
}

// CopySelectedSourceOriginal binds one already published selection before
// streaming. It retains both fresh metadata checks, full SHA, transport binding
// and late-revocation handling without an extra caller-side metadata request.
func (c *Client) CopySelectedSourceOriginal(ctx context.Context, session, asset, expectedSHA string, expectedBytes, maxBytes int64, dst io.Writer) (protocol.SourceOriginal, error) {
	var empty protocol.SourceOriginal
	if dst == nil || expectedBytes < 0 || expectedBytes > maxBytes || len(expectedSHA) != 64 {
		return empty, fmt.Errorf("迁入原件选择无效")
	}
	m, err := c.SourceOriginal(ctx, session, asset, maxBytes)
	if err != nil {
		return empty, err
	}
	if m.SHA256 != expectedSHA || m.ByteSize != expectedBytes {
		return empty, fmt.Errorf("迁入原件与已发布选择不符")
	}
	if err = c.copySourceOriginalBytes(ctx, session, m, maxBytes, dst); err != nil {
		return empty, err
	}
	return m, nil
}
func (c *Client) copySourceOriginalBytes(ctx context.Context, session string, expected protocol.SourceOriginal, maxBytes int64, dst io.Writer) error {
	response, err := c.sourceOriginalRequest(ctx, session, expected.AssetID, true)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.ContentLength != expected.ByteSize || response.Header.Get("Content-Type") != expected.MIME || response.Header.Get("X-FPL-Original-SHA256") != expected.SHA256 || response.Header.Get("X-FPL-Original-Asset") != expected.AssetID || response.Header.Get("X-FPL-Original-Application") != c.application || response.Header.Get("Content-Encoding") != "" {
		return fmt.Errorf("迁入原件传输绑定无效")
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(response.Body, expected.ByteSize+1))
	if err != nil || n != expected.ByteSize || hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
		return fmt.Errorf("迁入原件字节不完整或摘要不符")
	}
	after, err := c.SourceOriginal(ctx, session, expected.AssetID, maxBytes)
	if err != nil {
		return err
	}
	if after != expected {
		return fmt.Errorf("迁入原件读取后绑定已变化")
	}
	return nil
}
