package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) integrationExecutionPath(kind, id, operation string) (string, error) {
	if !configurationID(id) || kind != "tool-apis" && kind != "mcp" {
		return "", fmt.Errorf("集成标识无效")
	}
	return "/v1/applications/" + c.application + "/integrations/" + kind + "/" + url.PathEscape(id) + "/" + operation, nil
}

// Validation/execution waits are bounded by MCP's configured 120-second limit,
// owned cleanup and local receipt delivery. Timeout never retries the write.
func (c *Client) ValidateIntegration(ctx context.Context, session, kind, id string, input json.RawMessage) (json.RawMessage, error) {
	path, err := c.integrationExecutionPath(kind, id, "validate")
	if err != nil {
		return nil, err
	}
	return c.integrationRequest(ctx, session, "POST", path, input, 32<<20, 150*time.Second)
}

func (c *Client) CallIntegration(ctx context.Context, session, kind, id string, input json.RawMessage) (protocol.Task, error) {
	path, err := c.integrationExecutionPath(kind, id, "call")
	if err != nil {
		return protocol.Task{}, err
	}
	return c.integrationTaskRequest(ctx, session, "POST", path, input, 150*time.Second)
}

func (c *Client) ReconcileIntegrationValidation(ctx context.Context, session, id string) (protocol.ValidationReconcile, error) {
	if !configurationID(id) {
		return protocol.ValidationReconcile{}, fmt.Errorf("验证标识无效")
	}
	raw, err := c.configurationRequest(ctx, session, "POST", "/v1/applications/"+c.application+"/integrations/validation-attempts/"+url.PathEscape(id)+"/reconcile", json.RawMessage(`{}`))
	var out protocol.ValidationReconcile
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &out) != nil || out.ID != id || !out.Released || out.Status != "completed" && out.Status != "not-started" {
		return out, fmt.Errorf("Core 验证核对回执无效")
	}
	return out, nil
}

func (c *Client) IntegrationTask(ctx context.Context, session, id string) (protocol.Task, error) {
	if !configurationID(id) {
		return protocol.Task{}, fmt.Errorf("集成任务标识无效")
	}
	return c.integrationTaskRequest(ctx, session, "GET", "/v1/applications/"+c.application+"/integrations/tasks/"+url.PathEscape(id), nil, 0)
}

func (c *Client) CancelIntegrationTask(ctx context.Context, session, id string) (protocol.Task, error) {
	if !configurationID(id) {
		return protocol.Task{}, fmt.Errorf("集成任务标识无效")
	}
	return c.integrationTaskRequest(ctx, session, "POST", "/v1/applications/"+c.application+"/integrations/tasks/"+url.PathEscape(id)+"/cancel", json.RawMessage(`{}`), 0)
}

func (c *Client) integrationTaskRequest(ctx context.Context, session, method, path string, input json.RawMessage, timeout time.Duration) (out protocol.Task, err error) {
	raw, err := c.integrationRequest(ctx, session, method, path, input, 32<<20, timeout)
	if err != nil {
		return out, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	err = decoder.Decode(&out)
	return out, err
}

func (c *Client) IntegrationTaskEvents(ctx context.Context, session, id string, after int64) ([]protocol.TaskEvent, error) {
	if !configurationID(id) || after < 0 {
		return nil, fmt.Errorf("集成事件位置无效")
	}
	raw, err := c.integrationRequest(ctx, session, "GET", fmt.Sprintf("/v1/applications/%s/integrations/tasks/%s/events?after=%d", c.application, url.PathEscape(id), after), nil, 32<<20, 0)
	if err != nil {
		return nil, err
	}
	var out struct {
		Events []protocol.TaskEvent `json:"events"`
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Events, nil
}
