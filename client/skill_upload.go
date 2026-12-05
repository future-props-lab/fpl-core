package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// UploadSkill forwards the existing multipart contract through one finite
// application port. It never buffers ZIPs into JSON or repeats a lost write.
func (c *Client) UploadSkill(ctx context.Context, session, id, contentType string, source io.Reader) (json.RawMessage, error) {
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || media != "multipart/form-data" || params["boundary"] == "" || len(params["boundary"]) > 200 || source == nil || session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") {
		return nil, fmt.Errorf("Skill 上传请求无效")
	}
	path := "/v1/applications/" + c.application + "/integrations/skills"
	if id != "" {
		if !configurationID(id) {
			return nil, fmt.Errorf("Skill 标识无效")
		}
		path += "/" + url.PathEscape(id) + "/versions"
	}
	r, err := http.NewRequestWithContext(ctx, "POST", c.origin+path, source)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.credential)
	r.Header.Set("X-FPL-User-Session", session)
	r.Header.Set("Content-Type", contentType)
	response, err := c.http.Do(r)
	if err != nil {
		return nil, fmt.Errorf("Core Skill 上传传输中断，请核对目录与版本；未自动重试")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core Skill 上传失败"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return nil, &problem
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 || !json.Valid(raw) {
		return nil, fmt.Errorf("Core Skill 上传回执无效")
	}
	return raw, nil
}
