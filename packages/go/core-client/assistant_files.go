package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// AssistantFileContent and ImportAssistantFile are finite streaming transports.
// They carry the original application browser session separately from service
// credentials; neither token is copied from caller-provided HTTP headers.
func (c *Client) AssistantFileContent(ctx context.Context, session, id, kind, name string) (*http.Response, error) {
	return c.assistantFileRequest(ctx, session, "GET", id, "files/"+url.PathEscape(kind)+"/"+url.PathEscape(name), nil)
}
func (c *Client) ImportAssistantFile(ctx context.Context, session, id, name string, input io.Reader) (protocol.AssistantWorkFile, error) {
	var out protocol.AssistantWorkFile
	r, err := c.assistantFileRequest(ctx, session, "POST", id, "imports/"+url.PathEscape(name), input)
	if err != nil {
		return out, err
	}
	defer r.Body.Close()
	if err = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&out); err != nil {
		return out, fmt.Errorf("Core 会话文件回执无效")
	}
	return out, nil
}
func (c *Client) assistantFileRequest(ctx context.Context, session, method, id, suffix string, input io.Reader) (*http.Response, error) {
	if session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") {
		return nil, fmt.Errorf("应用会话无效")
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00") {
		return nil, fmt.Errorf("会话标识无效")
	}
	path := "/v1/applications/" + c.application + "/assistant/conversations/" + url.PathEscape(id) + "/" + suffix
	r, err := http.NewRequestWithContext(ctx, method, c.origin+path, input)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.credential)
	r.Header.Set("X-FPL-User-Session", session)
	r.Header.Set("Content-Type", "application/octet-stream")
	response, err := c.http.Do(r)
	if err != nil {
		return nil, fmt.Errorf("Core 会话文件传输中断，未自动重试")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core 会话文件请求失败"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return nil, &problem
	}
	return response, nil
}
