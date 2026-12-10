package client

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// ImportFileLibrary forwards a bounded multipart stream without JSON/base64 or
// retries. A broken acknowledgement is resolved through FileLibraryImportStatus.
func (c *Client) ImportFileLibrary(ctx context.Context, session, kind, contentType string, input io.Reader) (protocol.LibraryImportResult, error) {
	var out protocol.LibraryImportResult
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || media != "multipart/form-data" || params["boundary"] == "" || (kind != "directory" && kind != "archive") {
		return out, fmt.Errorf("导入表单无效")
	}
	err = c.libraryTransfer(ctx, session, "POST", kind+"-imports", contentType, input, &out)
	return out, err
}
func (c *Client) FileLibraryImportStatus(ctx context.Context, session, id string) (protocol.LibraryImportStatus, error) {
	var out protocol.LibraryImportStatus
	if id == "" || len(id) > 128 || strings.ContainsAny(id, "/\\\x00") {
		return out, fmt.Errorf("导入请求标识无效")
	}
	err := c.libraryTransfer(ctx, session, "GET", "imports/"+url.PathEscape(id), "", nil, &out)
	return out, err
}
func (c *Client) libraryTransfer(ctx context.Context, session, method, suffix, contentType string, input io.Reader, out any) error {
	if session == "" || len(session) > 256 || strings.ContainsAny(session, "\r\n") {
		return fmt.Errorf("应用会话无效")
	}
	r, err := http.NewRequestWithContext(ctx, method, c.origin+"/v1/applications/"+c.application+"/file-library/"+suffix, input)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+c.credential)
	r.Header.Set("X-FPL-User-Session", session)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	response, err := c.http.Do(r)
	if err != nil {
		return fmt.Errorf("Core 导入传输中断，请核对原请求回执；未自动重试")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core 文件导入失败"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return &problem
	}
	return json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(out)
}
