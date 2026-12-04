package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/protocol"
)

func (d *HTTPDriver) transcribe(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	file, info, err := d.Resources.Content(ctx, r.ResourceIDs[0])
	if err != nil {
		return nil, &OutcomeError{Code: "invalid_input", Message: "待识别音频不可用"}
	}
	defer file.Close()
	if !strings.HasPrefix(info.MIMEType, "audio/") || info.ByteSize <= 0 || info.ByteSize > protocol.MaxTranscriptionBytes {
		return nil, &OutcomeError{Code: "asr_input_too_large", Message: "识别音频必须有效且不超过 10 MiB"}
	}
	secret, err := d.Catalog.Secret(ctx, c.CredentialRef)
	if err != nil {
		return nil, &OutcomeError{Code: "credential_unreadable", Message: "无法读取模型凭据"}
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("model", r.Model); err != nil {
		return nil, err
	}
	if err := writer.WriteField("response_format", "json"); err != nil {
		return nil, err
	}
	if language, ok := r.Parameters["language"].(string); ok && language != "" && language != "auto" {
		if err := writer.WriteField("language", language); err != nil {
			return nil, err
		}
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": info.Name}))
	header.Set("Content-Type", info.MIMEType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, io.LimitReader(file, protocol.MaxTranscriptionBytes+1)); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, &OutcomeError{Code: "invalid_connection", Message: "模型连接地址无效"}
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/audio/transcriptions"
	base.RawPath = ""
	base.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, "POST", base.String(), &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+secret)
	response, err := d.client.Do(req)
	if err != nil {
		return nil, &OutcomeError{Code: "upstream_result_unknown", Message: "识别结果未确认，请核对原任务；不会自动重提", Uncertain: true}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &OutcomeError{Code: "upstream_rejected", Message: "语音识别供应商拒绝了请求"}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20+1))
	if err != nil || len(raw) > 8<<20 {
		return nil, &OutcomeError{Code: "invalid_result", Message: "语音识别结果未能完整读取", Uncertain: true}
	}
	var payload struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Text == nil {
		return nil, &OutcomeError{Code: "invalid_result", Message: "语音识别响应缺少有效文本", Uncertain: true}
	}
	if err := emit(*payload.Text); err != nil {
		return nil, err
	}
	result, _ := json.Marshal(map[string]any{"text": *payload.Text, "segments": []any{}, "words": []any{}, "detail": nil, "resources": []protocol.Resource{}, "usage": nil})
	return result, nil
}
