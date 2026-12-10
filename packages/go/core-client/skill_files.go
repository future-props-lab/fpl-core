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
)

func (c *Client) ReadSkill(ctx context.Context, session string, q protocol.SkillRead) (json.RawMessage, error) {
	path, err := c.skillReadPath(q)
	if err != nil {
		return nil, err
	}
	if q.View == "media" || q.View == "archive" {
		return nil, fmt.Errorf("图片使用独立字节端口")
	}
	return c.configurationRequest(ctx, session, "GET", path, nil)
}
func (c *Client) SkillMedia(ctx context.Context, session, id, version, relative string) (*http.Response, error) {
	return c.skillBytes(ctx, session, protocol.SkillRead{ID: id, Version: version, Path: relative, View: "media"})
}
func (c *Client) SkillArchive(ctx context.Context, session, id, version string) (*http.Response, error) {
	return c.skillBytes(ctx, session, protocol.SkillRead{ID: id, Version: version, View: "archive"})
}
func (c *Client) skillBytes(ctx context.Context, session string, q protocol.SkillRead) (*http.Response, error) {
	path, err := c.skillReadPath(q)
	if err != nil {
		return nil, err
	}
	if session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") {
		return nil, fmt.Errorf("应用会话无效")
	}
	r, err := http.NewRequestWithContext(ctx, "GET", c.origin+path, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.credential)
	r.Header.Set("X-FPL-User-Session", session)
	response, err := c.http.Do(r)
	if err != nil {
		return nil, fmt.Errorf("Core Skill 文件传输中断，未自动重试")
	}
	if response.StatusCode != 200 {
		defer response.Body.Close()
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core Skill 文件请求失败"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return nil, &problem
	}
	return response, nil
}
func (c *Client) skillReadPath(q protocol.SkillRead) (string, error) {
	if !configurationID(q.ID) {
		return "", fmt.Errorf("Skill 标识无效")
	}
	base := "/v1/applications/" + c.application + "/integrations/skills/" + url.PathEscape(q.ID) + "/versions"
	if q.View == "versions" {
		return base, nil
	}
	if !configurationID(q.Version) || len(q.Version) > 24 {
		return "", fmt.Errorf("Skill 版本无效")
	}
	base += "/" + url.PathEscape(q.Version)
	switch q.View {
	case "version":
		return base, nil
	case "files":
		return base + "/files", nil
	case "markdown":
		return base + "/skill-md", nil
	case "archive":
		return base + "/content", nil
	case "text", "media":
		suffix := "content"
		if q.View == "media" {
			suffix = "media"
		}
		return base + "/files/" + suffix + "?path=" + url.QueryEscape(q.Path), nil
	}
	return "", fmt.Errorf("Skill 读取类别无效")
}
