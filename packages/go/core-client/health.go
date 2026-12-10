package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type Health struct {
	Ready    bool   `json:"ready"`
	Service  string `json:"service"`
	Runtime  string `json:"runtime"`
	Version  string `json:"version"`
	Instance string `json:"instance"`
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var result Health
	r, err := http.NewRequestWithContext(ctx, "GET", c.origin+"/ready", nil)
	if err != nil {
		return result, err
	}
	response, err := c.http.Do(r)
	if err != nil {
		return result, fmt.Errorf("Core 服务不可用")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return result, fmt.Errorf("Core 服务未就绪")
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&result); err != nil || !result.Ready || result.Service != "fpl-core" || result.Runtime != "go" || result.Instance == "" {
		return Health{}, fmt.Errorf("Core 服务就绪回执无效")
	}
	return result, nil
}
