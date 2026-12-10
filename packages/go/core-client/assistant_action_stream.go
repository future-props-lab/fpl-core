package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AssistantActionStream submits exactly one approved action, without retries.
// Only this finite transport extends the normal 30-second SDK deadline.
func (c *Client) AssistantActionStream(ctx context.Context, session, conversation, action string) (*http.Response, error) {
	for _, id := range []string{conversation, action} {
		if id == "" || id == "." || id == ".." || len(id) > 200 || strings.ContainsAny(id, "/\\\x00") {
			return nil, fmt.Errorf("助手操作标识无效")
		}
	}
	if session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") {
		return nil, fmt.Errorf("应用会话无效")
	}
	path := "/v1/applications/" + c.application + "/assistant/conversations/" + url.PathEscape(conversation) + "/actions/" + url.PathEscape(action) + "/execute/stream"
	request, err := http.NewRequestWithContext(ctx, "POST", c.origin+path, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.credential)
	request.Header.Set("X-FPL-User-Session", session)
	request.Header.Set("Accept", "application/x-ndjson")
	streamClient := *c.http
	streamClient.Timeout = 150 * time.Second
	response, err := streamClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("Core执行输出流中断；没有自动重试")
	}
	if response.StatusCode != 200 {
		defer response.Body.Close()
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core操作执行未确认"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return nil, &problem
	}
	return response, nil
}
