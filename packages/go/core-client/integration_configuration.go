package client

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (c *Client) MutateIntegration(ctx context.Context, session string, change protocol.IntegrationMutation) (json.RawMessage, error) {
	if change.Kind != "tool-apis" && change.Kind != "mcp" && !(change.Kind == "skills" && (change.Action == "update" || change.Action == "delete")) {
		return nil, fmt.Errorf("集成类别无效")
	}
	method := map[string]string{"create": "POST", "update": "PATCH", "delete": "DELETE"}[change.Action]
	if method == "" {
		return nil, fmt.Errorf("集成操作无效")
	}
	path := "/v1/applications/" + c.application + "/integrations/" + change.Kind
	if change.Action != "create" {
		if !configurationID(change.ID) {
			return nil, fmt.Errorf("集成标识无效")
		}
		path += "/" + url.PathEscape(change.ID)
	}
	if method == "DELETE" {
		var input struct {
			Expected *int64 `json:"expected_revision"`
		}
		if json.Unmarshal(change.Input, &input) != nil || input.Expected == nil || *input.Expected < 0 {
			return nil, fmt.Errorf("集成修订无效")
		}
		path += fmt.Sprintf("?expected_revision=%d", *input.Expected)
	}
	return c.configurationRequest(ctx, session, method, path, change.Input)
}
func (c *Client) IntegrationRecord(ctx context.Context, session, kind, id string) (json.RawMessage, error) {
	if (kind != "tool-apis" && kind != "mcp" && kind != "skills") || !configurationID(id) {
		return nil, fmt.Errorf("集成标识无效")
	}
	return c.configurationRequest(ctx, session, "GET", "/v1/applications/"+c.application+"/integrations/"+kind+"/"+url.PathEscape(id), nil)
}
func (c *Client) IntegrationTools(ctx context.Context, session, id string) (json.RawMessage, error) {
	if !configurationID(id) {
		return nil, fmt.Errorf("集成标识无效")
	}
	return c.configurationRequest(ctx, session, "GET", "/v1/applications/"+c.application+"/integrations/mcp/"+url.PathEscape(id)+"/tools", nil)
}
func configurationID(id string) bool {
	return id != "" && len(id) <= 200 && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00")
}
func (c *Client) configurationRequest(ctx context.Context, session, method, path string, input json.RawMessage) (json.RawMessage, error) {
	return c.integrationRequest(ctx, session, method, path, input, 2<<20, 0)
}

func (c *Client) integrationRequest(ctx context.Context, session, method, path string, input json.RawMessage, replyLimit int64, timeout time.Duration) (json.RawMessage, error) {
	if session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") || len(input) > 2<<20 {
		return nil, fmt.Errorf("集成请求无效")
	}
	var body io.Reader
	if method != "GET" && method != "DELETE" {
		body = strings.NewReader(string(input))
	}
	r, err := http.NewRequestWithContext(ctx, method, c.origin+path, body)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.credential)
	r.Header.Set("X-FPL-User-Session", session)
	r.Header.Set("Content-Type", "application/json")
	transport := c.http
	if timeout > 0 {
		owned := *c.http
		owned.Timeout = timeout
		transport = &owned
	}
	response, err := transport.Do(r)
	if err != nil {
		return nil, fmt.Errorf("Core 集成请求中断，请核对当前配置；没有自动重试")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core 集成请求失败"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&problem)
		return nil, &problem
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, replyLimit+1))
	if err != nil || int64(len(raw)) > replyLimit || !json.Valid(raw) {
		return nil, fmt.Errorf("Core 集成回执无效")
	}
	return raw, nil
}
