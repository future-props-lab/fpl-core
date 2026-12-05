package execution

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type HTTPDriver struct {
	Catalog   catalog.Catalog
	Resources *resources.Library
	client    *http.Client
}

func NewHTTPDriver(c catalog.Catalog, resources *resources.Library) *HTTPDriver {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 45 * time.Second
	return &HTTPDriver{Catalog: c, Resources: resources, client: &http.Client{Transport: transport, Timeout: time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (d *HTTPDriver) Validate(r protocol.Execution, c catalog.Connection) error {
	if r.Kind == "model" && r.Capability == "speech_recognition" && c.Kind == "openai" && len(r.Tools) == 0 {
		if len(r.ResourceIDs) != 1 {
			return fault.New(422, "validation", "请选择一个待转写音频")
		}
		_, err := catalog.NormalizeURL(c.BaseURL)
		return err
	}
	if r.Kind != "model" || (c.Kind != "openai" && c.Kind != "deepseek" && c.Kind != "anthropic") || (r.Capability != "chat" && r.Capability != "vision") || len(r.Tools) > 0 {
		return fault.New(422, "unsupported_execution", "此执行方式尚未接入当前 Go 执行器")
	}
	if _, err := catalog.NormalizeURL(c.BaseURL); err != nil {
		return err
	}
	if len(r.ResourceIDs) > 5 {
		return fault.New(422, "validation", "单次消息最多使用五个图像引用")
	}
	for _, m := range r.Messages {
		if len(m.ResourceIDs) > 5 {
			return fault.New(422, "validation", "消息图像引用过多")
		}
	}
	return nil
}
func (d *HTTPDriver) image(ctx context.Context, id string, anthropic bool) (map[string]any, error) {
	f, info, err := d.Resources.Content(ctx, id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info.ByteSize > 20<<20 || (info.MIMEType != "image/png" && info.MIMEType != "image/jpeg" && info.MIMEType != "image/webp" && info.MIMEType != "image/gif") {
		return nil, fault.New(422, "validation", "图像格式或大小不适合模型输入")
	}
	data, err := io.ReadAll(io.LimitReader(f, 20<<20+1))
	if err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	if anthropic {
		return map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": info.MIMEType, "data": encoded}}, nil
	}
	return map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + info.MIMEType + ";base64," + encoded}}, nil
}
func (d *HTTPDriver) payload(ctx context.Context, r protocol.Execution, c catalog.Connection) (map[string]any, error) {
	messages := []map[string]any{}
	system, _ := r.Parameters["system"].(string)
	if system != "" && c.Kind != "anthropic" {
		messages = append(messages, map[string]any{"role": "system", "content": system})
	}
	input := r.Messages
	if len(input) == 0 {
		input = []protocol.Message{{Role: "user", Content: r.Prompt, ResourceIDs: r.ResourceIDs}}
	}
	for _, m := range input {
		var content any = m.Content
		if len(m.ResourceIDs) > 0 {
			parts := []map[string]any{{"type": "text", "text": m.Content}}
			for _, id := range m.ResourceIDs {
				part, err := d.image(ctx, id, c.Kind == "anthropic")
				if err != nil {
					return nil, err
				}
				parts = append(parts, part)
			}
			content = parts
		}
		messages = append(messages, map[string]any{"role": m.Role, "content": content})
	}
	payload := map[string]any{"model": r.Model, "messages": messages, "stream": true, "temperature": json.Number("0.7"), "max_tokens": 4096}
	if system != "" && c.Kind == "anthropic" {
		payload["system"] = system
	}
	// Parameters cannot replace messages, model, stream, URL or credentials.
	for _, key := range []string{"temperature", "top_p", "max_tokens", "stop", "seed", "frequency_penalty", "presence_penalty", "reasoning_effort"} {
		if value, ok := r.Parameters[key]; ok {
			payload[key] = value
		}
	}
	if c.Kind == "anthropic" {
		if _, ok := payload["max_tokens"]; !ok {
			payload["max_tokens"] = 4096
		}
	}
	return payload, nil
}
func (d *HTTPDriver) Execute(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit) (json.RawMessage, error) {
	if err := d.Validate(r, c); err != nil {
		return nil, &OutcomeError{Code: "unsupported_execution", Message: "执行方式不可用"}
	}
	if r.Capability == "speech_recognition" {
		return d.transcribe(ctx, r, c, emit)
	}
	payload, err := d.payload(ctx, r, c)
	if err != nil {
		return nil, &OutcomeError{Code: "invalid_input", Message: "模型输入资源不可用"}
	}
	secret, err := d.Catalog.Secret(ctx, c.CredentialRef)
	if err != nil {
		return nil, &OutcomeError{Code: "credential_unreadable", Message: "无法读取模型凭据"}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, &OutcomeError{Code: "invalid_input", Message: "模型输入无效"}
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, &OutcomeError{Code: "invalid_connection", Message: "模型连接地址无效"}
	}
	endpoint := "/chat/completions"
	if c.Kind == "anthropic" {
		endpoint = "/messages"
	}
	base.Path = strings.TrimRight(base.Path, "/") + endpoint
	base.RawPath = ""
	base.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, "POST", base.String(), bytes.NewReader(data))
	if err != nil {
		return nil, &OutcomeError{Code: "invalid_connection", Message: "无法创建模型请求"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.Kind == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("x-api-key", secret)
	} else if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	// A paid POST is sent once. Transport errors never trigger an application retry.
	response, err := d.client.Do(req)
	if err != nil {
		return nil, &OutcomeError{Code: "upstream_result_unknown", Message: "供应商结果未确认，请核对原任务；不会自动重提", Uncertain: true}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &OutcomeError{Code: "upstream_rejected", Message: "供应商拒绝了请求，请检查模型连接与额度"}
	}
	if !strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		return nil, &OutcomeError{Code: "invalid_stream", Message: "供应商未返回预期的事件流", Uncertain: true}
	}
	return readStream(response.Body, c.Kind, emit)
}

func readStream(body io.Reader, kind string, emit Emit) (json.RawMessage, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	done, finished := false, false
	var usage json.RawMessage
	var eventData strings.Builder
	consume := func() error {
		if eventData.Len() == 0 {
			return nil
		}
		raw := strings.TrimSuffix(eventData.String(), "\n")
		eventData.Reset()
		if raw == "[DONE]" {
			done = true
			return nil
		}
		var v struct {
			Type    string          `json:"type"`
			Usage   json.RawMessage `json:"usage"`
			Message struct {
				Usage json.RawMessage `json:"usage"`
			} `json:"message"`
			Delta struct {
				Type       string  `json:"type"`
				Text       string  `json:"text"`
				StopReason *string `json:"stop_reason"`
			} `json:"delta"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		if len(v.Usage) > 0 && string(v.Usage) != "null" {
			usage = v.Usage
		}
		if kind == "anthropic" {
			if v.Type == "error" {
				return &OutcomeError{Code: "upstream_stream_error", Message: "供应商在执行期间报告错误", Uncertain: true}
			}
			if v.Type == "message_stop" {
				done = true
			}
			if v.Delta.StopReason != nil {
				finished = true
			}
			if v.Type == "content_block_delta" && v.Delta.Type == "text_delta" && v.Delta.Text != "" {
				return emit(v.Delta.Text)
			}
		} else {
			for _, choice := range v.Choices {
				if choice.FinishReason != nil {
					finished = true
				}
				if choice.Delta.Content != "" {
					if err := emit(choice.Delta.Content); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := consume(); err != nil {
				return nil, &OutcomeError{Code: "incomplete_stream", Message: "模型流未正常结束", Uncertain: true}
			}
			if done {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if eventData.Len()+len(line) > 2<<20 {
				return nil, &OutcomeError{Code: "output_limit", Message: "模型事件超过大小限制", Uncertain: true}
			}
			eventData.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			eventData.WriteByte('\n')
		}
	}
	if scanner.Err() != nil || !done || !finished {
		return nil, &OutcomeError{Code: "incomplete_stream", Message: "模型流未正常结束，请核对原结果", Uncertain: true}
	}
	if len(usage) == 0 {
		usage = json.RawMessage(`null`)
	}
	result, _ := json.Marshal(map[string]any{"resources": []protocol.Resource{}, "usage": usage})
	return result, nil
}
