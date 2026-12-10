package execution

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
)

func standardError(code string, uncertain bool) error {
	message := protocol.ModelFailureReason(code)
	if message == "" {
		message = "模型接口处理失败（" + code + "）"
	}
	if uncertain && !strings.Contains(message, "原任务") {
		message += "；结果尚未确认，请核对原任务，不会自动重新提交"
	}
	return &OutcomeError{Code: code, Message: message, Uncertain: uncertain}
}

// SDK overrides use reflection for map values and encode json.Number as its
// underlying string. Preserve the public decoder's exact JSON number tokens
// (including integers beyond float64 precision) with the SDK's raw JSON input.
func sdkJSONBody(body map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, standardError("invalid_input", false)
	}
	return json.RawMessage(raw), nil
}
func sdkError(err error) error {
	if err == nil {
		return nil
	}
	var api *openai.Error
	if errors.As(err, &api) {
		uncertain := !(api.StatusCode >= 400 && api.StatusCode < 500 && api.StatusCode != 408 && api.StatusCode != 409 && api.StatusCode != 429)
		code := "upstream_rejected"
		if uncertain {
			code = "upstream_result_unknown"
		}
		reasons := map[int]string{400: "模型请求参数不正确", 401: "模型服务鉴权失败，请检查API密钥", 403: "模型服务拒绝访问，请检查模型授权", 404: "模型或接口不存在，请检查模型ID和接入地址", 413: "输入文件超过模型服务限制", 422: "模型参数未通过校验", 429: "模型服务限流或额度不足", 500: "模型服务内部错误", 502: "模型网关上游异常", 503: "模型服务暂不可用", 504: "模型服务响应超时"}
		message := reasons[api.StatusCode]
		if message == "" {
			message = "模型服务返回异常"
		}
		message += fmt.Sprintf("（HTTP %d）", api.StatusCode)
		if detail := protocol.PublicModelReason(api.Message); detail != "" {
			message += "：" + detail
		}
		if uncertain {
			message += "；结果尚未确认，请核对原任务，避免重复提交"
		}
		return &OutcomeError{Code: code, Message: message, Uncertain: uncertain}
	}
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout()) {
		return &OutcomeError{Code: "upstream_result_unknown", Message: "连接模型服务超时；结果尚未确认，请核对原任务，避免重复提交", Uncertain: true}
	}
	if errors.As(err, &network) {
		return &OutcomeError{Code: "upstream_result_unknown", Message: "无法连接模型服务，请检查接入地址和服务运行状态；结果尚未确认，请核对原任务", Uncertain: true}
	}
	return standardError("upstream_result_unknown", true)
}

func (d *HTTPDriver) sdk(ctx context.Context, c catalog.Connection) (openai.Client, error) {
	secret, e := d.Catalog.Secret(ctx, c.CredentialRef)
	if e != nil {
		return openai.Client{}, standardError("credential_unreadable", false)
	}
	opts := []option.RequestOption{option.WithBaseURL(c.BaseURL + "/"), option.WithAPIKey(secret), option.WithMaxRetries(0), option.WithHTTPClient(d.client), option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		if a, ok := CurrentModelAuthority(req.Context()); ok {
			if e := a.Check(req.Context()); e != nil {
				return nil, e
			}
		} else {
			return nil, standardError("model_authority_required", false)
		}
		response, e := next(req)
		if response != nil && response.Body != nil {
			limit := int64(128 << 20)
			if response.StatusCode >= 300 {
				limit = 1 << 20
			}
			response.Body = &sdkBoundedBody{ReadCloser: response.Body, remaining: limit}
		}
		return response, e
	})}
	if secret == "" {
		opts = append(opts, option.WithHeaderDel("Authorization"))
	}
	if strings.HasPrefix(c.BaseURL, "http://") {
		opts = append(opts, option.WithUnsafeAllowHTTP())
	}
	return openai.NewClient(opts...), nil
}

type sdkBoundedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *sdkBoundedBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, fmt.Errorf("model response size limit")
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, e := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	return n, e
}

func (d *HTTPDriver) inputResource(ctx context.Context, app, id string) (*os.File, protocol.Resource, error) {
	if d.Resources == nil {
		return nil, protocol.Resource{}, fault.New(422, "resource_unavailable", "素材端口未配置")
	}
	f, r, e := d.Resources.Content(ctx, id)
	if e != nil {
		return f, r, e
	}
	if r.ApplicationID != app && r.ApplicationID != "core" {
		f.Close()
		return nil, r, fault.New(403, "resource_scope", "此应用未持有输入素材")
	}
	return f, r, nil
}
func (d *HTTPDriver) content(ctx context.Context, app string, p protocol.ContentPart, response bool) (any, error) {
	if p.Type == "text" {
		t := "text"
		if response {
			t = "input_text"
		}
		return map[string]any{"type": t, "text": p.Text}, nil
	}
	if p.Type == "data" {
		t := "text"
		if response {
			t = "input_text"
		}
		return map[string]any{"type": t, "text": string(p.Data)}, nil
	}
	f, info, e := d.inputResource(ctx, app, p.ResourceID)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if info.ByteSize > 20<<20 {
		return nil, standardError("input_too_large", false)
	}
	raw, e := io.ReadAll(io.LimitReader(f, 20<<20+1))
	if e != nil || len(raw) > 20<<20 {
		return nil, standardError("input_unavailable", false)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	uri := "data:" + info.MIMEType + ";base64," + encoded
	switch p.Type {
	case "image":
		if !strings.HasPrefix(info.MIMEType, "image/") {
			break
		}
		if response {
			return map[string]any{"type": "input_image", "image_url": uri}, nil
		}
		return map[string]any{"type": "image_url", "image_url": map[string]string{"url": uri}}, nil
	case "audio":
		if response {
			break
		}
		format := map[string]string{"audio/wav": "wav", "audio/x-wav": "wav", "audio/mpeg": "mp3"}[info.MIMEType]
		if format == "" {
			break
		}
		return map[string]any{"type": "input_audio", "input_audio": map[string]string{"data": encoded, "format": format}}, nil
	case "video":
		if !strings.HasPrefix(info.MIMEType, "video/") {
			break
		}
		if response {
			return map[string]any{"type": "input_file", "filename": info.Name, "file_data": uri}, nil
		}
		// LiteLLM's documented chat video content extension. The configured
		// deployment must actually support video; Core never extracts frames.
		return map[string]any{"type": "video_url", "video_url": map[string]string{"url": uri}}, nil
	case "file":
		if response {
			return map[string]any{"type": "input_file", "filename": info.Name, "file_data": uri}, nil
		}
		return map[string]any{"type": "file", "file": map[string]string{"filename": info.Name, "file_data": uri}}, nil
	}
	return nil, fault.New(422, "unsupported_content", "所选接口不支持此媒体内容块，请选择声明支持该输入的服务")
}

func (d *HTTPDriver) standardPayload(ctx context.Context, r protocol.Execution, response bool) (map[string]any, error) {
	body := map[string]any{}
	for k, v := range r.Parameters {
		switch k {
		case "model", "messages", "input", "prompt", "stream", "tools", "api_key", "base_url", "authorization", "headers", "url", "file", "image", "input_reference":
			return nil, fault.New(422, "reserved_parameter", "参数不能覆盖模型、输入、凭据或服务地址")
		case "system", "operation":
			continue
		}
		body[k] = v
	}
	body["model"] = r.Model
	messages := r.Messages
	if len(messages) == 0 {
		messages = []protocol.Message{{Role: "user", Content: r.Prompt, ResourceIDs: r.ResourceIDs}}
	}
	input := []any{}
	if system, ok := r.Parameters["system"].(string); ok && system != "" {
		input = append(input, map[string]any{"role": "system", "content": system})
	}
	for _, m := range messages {
		if response && m.Role == "tool" && m.ToolCallID != "" {
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content})
			continue
		}
		parts := []any{}
		if m.Content != "" {
			v, _ := d.content(ctx, r.ApplicationID, protocol.ContentPart{Type: "text", Text: m.Content}, response)
			parts = append(parts, v)
		}
		toolCalls := []any{}
		for _, p := range m.Parts {
			if p.Type == "tool_call" {
				if response {
					input = append(input, map[string]any{"type": "function_call", "call_id": p.CallID, "name": p.Name, "arguments": string(p.Arguments)})
				} else {
					toolCalls = append(toolCalls, map[string]any{"id": p.CallID, "type": "function", "function": map[string]any{"name": p.Name, "arguments": string(p.Arguments)}})
				}
				continue
			}
			if p.Type == "tool_result" {
				text := p.Text
				if text == "" && len(p.Data) > 0 {
					text = string(p.Data)
				}
				if response {
					input = append(input, map[string]any{"type": "function_call_output", "call_id": p.CallID, "output": text})
				} else {
					input = append(input, map[string]any{"role": "tool", "tool_call_id": p.CallID, "content": text})
				}
				continue
			}
			v, e := d.content(ctx, r.ApplicationID, p, response)
			if e != nil {
				return nil, e
			}
			parts = append(parts, v)
		}
		for _, id := range m.ResourceIDs {
			v, e := d.content(ctx, r.ApplicationID, protocol.ContentPart{Type: "image", ResourceID: id}, response)
			if e != nil {
				return nil, e
			}
			parts = append(parts, v)
		}
		if len(parts) > 0 || len(toolCalls) > 0 {
			var content any = parts
			if len(m.Parts) == 0 && len(m.ResourceIDs) == 0 {
				content = m.Content
			}
			row := map[string]any{"role": m.Role, "content": content}
			if m.ToolCallID != "" {
				row["tool_call_id"] = m.ToolCallID
			}
			if len(toolCalls) > 0 {
				row["tool_calls"] = toolCalls
			}
			input = append(input, row)
		}
	}
	key := "messages"
	if response {
		key = "input"
	}
	body[key] = input
	if len(r.Tools) > 0 {
		body["tools"] = r.Tools
	}
	return body, nil
}

func (d *HTTPDriver) ExecuteObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	return d.executeStandard(ctx, r, c, emit, observe)
}
func (d *HTTPDriver) executeStandard(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if e := d.Validate(r, c); e != nil {
		return nil, standardValidationError(e)
	}
	if e := d.ValidateContext(ctx, r, c); e != nil {
		return nil, standardValidationError(e)
	}
	if c.Kind == "a2a" {
		return d.executeA2A(ctx, r, c, emit, nil, nil, observe)
	}
	client, e := d.sdk(ctx, c)
	if e != nil {
		return nil, e
	}
	switch r.Capability {
	case "speech_recognition":
		return d.sdkTranscribe(ctx, r, client, emit)
	case "speech_synthesis":
		return d.sdkSpeech(ctx, r, client, observe)
	case "audio_generation":
		return d.sdkAudio(ctx, r, client, emit, observe)
	case "image_generation":
		return d.sdkImages(ctx, r, client, observe)
	case "video_generation":
		return d.sdkVideo(ctx, r, client, "", observe)
	}
	body, e := d.standardPayload(ctx, r, c.Kind == "openai_responses")
	if e != nil {
		return nil, standardError("invalid_input", false)
	}
	encoded, e := sdkJSONBody(body)
	if e != nil {
		return nil, e
	}
	if c.Kind == "openai_responses" {
		stream := client.Responses.NewStreaming(ctx, param.Override[responses.ResponseNewParams](encoded))
		defer stream.Close()
		complete := false
		var final responses.Response
		for stream.Next() {
			v := stream.Current()
			switch v.Type {
			case "response.output_text.delta":
				if e := emit(v.Delta); e != nil {
					return nil, e
				}
			case "response.completed":
				final = v.Response
				complete = v.Response.Status == "completed"
			case "response.failed", "response.incomplete", "error":
				return nil, standardError("incomplete_stream", true)
			}
		}
		if stream.Err() != nil || !complete {
			return nil, standardError("incomplete_stream", true)
		}
		return json.Marshal(map[string]any{"resources": []protocol.Resource{}, "usage": final.Usage, "output": final.Output})
	}
	stream := client.Chat.Completions.NewStreaming(ctx, param.Override[openai.ChatCompletionNewParams](encoded))
	defer stream.Close()
	acc := openai.ChatCompletionAccumulator{}
	finished := false
	for stream.Next() {
		chunk := stream.Current()
		acc.AddChunk(chunk)
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				if e := emit(choice.Delta.Content); e != nil {
					return nil, e
				}
			}
			if choice.FinishReason != "" {
				finished = true
			}
		}
	}
	if stream.Err() != nil || !finished {
		return nil, standardError("incomplete_stream", true)
	}
	return json.Marshal(map[string]any{"resources": []protocol.Resource{}, "usage": acc.Usage, "choices": acc.Choices})
}

func (d *HTTPDriver) sdkTranscribe(ctx context.Context, r protocol.Execution, client openai.Client, emit Emit) (json.RawMessage, error) {
	f, info, e := d.inputResource(ctx, r.ApplicationID, r.ResourceIDs[0])
	if e != nil {
		return nil, standardError("invalid_input", false)
	}
	defer f.Close()
	if !strings.HasPrefix(info.MIMEType, "audio/") || info.ByteSize > protocol.MaxTranscriptionBytes {
		return nil, standardError("invalid_input", false)
	}
	body := openai.AudioTranscriptionNewParams{File: openai.File(f, info.Name, info.MIMEType), Model: openai.AudioModel(r.Model)}
	extra := map[string]any{"response_format": "json"}
	for k, v := range r.Parameters {
		if k == "model" || k == "file" || k == "stream" {
			return nil, standardError("reserved_parameter", false)
		}
		if k == "language" && v == "auto" {
			continue
		}
		extra[k] = v
	}
	body.SetExtraFields(extra)
	result, e := client.Audio.Transcriptions.New(ctx, body)
	if e != nil {
		return nil, sdkError(e)
	}
	if e := emit(result.Text); e != nil {
		return nil, e
	}
	return json.Marshal(map[string]any{"text": result.Text, "segments": result.Segments, "words": result.Words, "resources": []protocol.Resource{}})
}
func (d *HTTPDriver) saveStream(ctx context.Context, r protocol.Execution, slot, mimeType string, input io.Reader, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	a, ok := CurrentModelAuthority(ctx)
	if !ok || d.Results == nil || observe == nil {
		return protocol.Resource{}, standardError("model_observer_required", true)
	}
	if e := saveStandard(observe, standardRecord{Slot: slot}, true); e != nil {
		return protocol.Resource{}, e
	}
	reader := bufio.NewReader(input)
	if strings.HasPrefix(mimeType, "image/") || strings.HasPrefix(mimeType, "video/") || strings.HasPrefix(mimeType, "audio/") && mimeType != "audio/pcm" {
		head, _ := reader.Peek(512)
		kind, _, _ := videoprovider.GeneratedMediaType(head, mimeType)
		valid := kind != "" || mimeType == "audio/flac" && len(head) >= 4 && string(head[:4]) == "fLaC" || mimeType == "audio/aac" && len(head) >= 2 && head[0] == 0xff && head[1]&0xf6 == 0xf0
		if !valid {
			return protocol.Resource{}, standardError("generated_media_type_unconfirmed", true)
		}
	}
	var stream io.Reader = reader
	if closer, ok := input.(io.Closer); ok {
		stream = &sdkStreamReader{reader, closer}
	}
	resource, e := d.Results.MaterializeStream(ctx, a.TaskID(), r.ApplicationID, slot, mimeType, stream, a.Check, observe)
	if e != nil {
		return resource, standardError("result_delivery_unconfirmed", true)
	}
	return resource, nil
}

type sdkStreamReader struct {
	io.Reader
	io.Closer
}

func (d *HTTPDriver) sdkSpeech(ctx context.Context, r protocol.Execution, client openai.Client, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if _, ok := CurrentModelAuthority(ctx); !ok || d.Results == nil || observe == nil {
		return nil, standardError("model_observer_required", false)
	}
	body := map[string]any{"model": r.Model, "input": r.Prompt, "response_format": "wav"}
	for k, v := range r.Parameters {
		if k == "model" || k == "input" || k == "stream_format" {
			return nil, standardError("reserved_parameter", false)
		}
		body[k] = v
	}
	format, _ := body["response_format"].(string)
	mt := map[string]string{"wav": "audio/wav", "mp3": "audio/mpeg", "opus": "audio/ogg", "flac": "audio/flac", "aac": "audio/aac", "pcm": "audio/pcm"}[format]
	if mt == "" {
		return nil, standardError("unsupported_audio_format", false)
	}
	encoded, e := sdkJSONBody(body)
	if e != nil {
		return nil, e
	}
	response, e := client.Audio.Speech.New(ctx, param.Override[openai.AudioSpeechNewParams](encoded))
	if e != nil {
		return nil, sdkError(e)
	}
	defer response.Body.Close()
	if declared, _, err := mime.ParseMediaType(response.Header.Get("Content-Type")); err == nil && declared != "application/octet-stream" {
		if declared == "audio/x-wav" || declared == "audio/wave" {
			declared = "audio/wav"
		}
		if !strings.HasPrefix(declared, "audio/") {
			return nil, standardError("invalid_result", true)
		}
		mt = declared
	}
	resource, e := d.saveStream(ctx, r, "speech", mt, response.Body, observe)
	if e != nil {
		return nil, e
	}
	return json.Marshal(map[string]any{"resources": []protocol.Resource{resource}})
}

// Workshop resource IDs are local routing metadata. Only the ordered files
// belong on the provider's image edit endpoint.
func imageInputOrder(r protocol.Execution) ([]string, error) {
	list, hasList := r.Parameters["reference_asset_ids"]
	single, hasSingle := r.Parameters["reference_asset_id"]
	if !hasList && !hasSingle {
		return r.ResourceIDs, nil
	}
	var ids []string
	if list != nil {
		raw, err := json.Marshal(list)
		if err != nil || json.Unmarshal(raw, &ids) != nil {
			return nil, standardError("invalid_reference_layout", false)
		}
	}
	if single != nil {
		id, ok := single.(string)
		if !ok {
			return nil, standardError("invalid_reference_layout", false)
		}
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) != len(r.ResourceIDs) {
		return nil, standardError("invalid_reference_layout", false)
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] || !slices.Contains(r.ResourceIDs, id) {
			return nil, standardError("invalid_reference_layout", false)
		}
		seen[id] = true
	}
	return ids, nil
}

func (d *HTTPDriver) sdkImages(ctx context.Context, r protocol.Execution, client openai.Client, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if _, ok := CurrentModelAuthority(ctx); !ok || d.Results == nil || observe == nil {
		return nil, standardError("model_observer_required", false)
	}
	ids, err := imageInputOrder(r)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"model": r.Model, "prompt": r.Prompt}
	for k, v := range r.Parameters {
		if k == "operation" || k == "reference_asset_id" || k == "reference_asset_ids" || v == nil {
			continue
		}
		if k == "model" || k == "prompt" || k == "image" || k == "mask" {
			return nil, standardError("reserved_parameter", false)
		}
		body[k] = v
	}
	var result *openai.ImagesResponse
	var e error
	if len(ids) > 0 {
		files := []io.Reader{}
		for _, id := range ids {
			f, info, err := d.inputResource(ctx, r.ApplicationID, id)
			if err != nil {
				return nil, standardError("invalid_input", false)
			}
			defer f.Close()
			files = append(files, openai.File(f, info.Name, info.MIMEType))
		}
		params := openai.ImageEditParams{Image: openai.ImageEditParamsImageUnion{OfFileArray: files}, Prompt: r.Prompt}
		// Prompt is already emitted by the typed multipart field. The SDK's
		// extra multipart fields accept strings only; retain JSON numbers as
		// their exact wire representation instead of silently dropping fields.
		extra := map[string]any{}
		for key, value := range body {
			if key == "prompt" {
				continue
			}
			if text, ok := value.(string); ok {
				extra[key] = text
			} else {
				encoded, err := json.Marshal(value)
				if err != nil {
					return nil, standardError("invalid_input", false)
				}
				extra[key] = string(encoded)
			}
		}
		params.SetExtraFields(extra)
		result, e = client.Images.Edit(ctx, params)
	} else {
		encoded, err := sdkJSONBody(body)
		if err != nil {
			return nil, err
		}
		result, e = client.Images.Generate(ctx, param.Override[openai.ImageGenerateParams](encoded))
	}
	if e != nil {
		return nil, sdkError(e)
	}
	resources := []protocol.Resource{}
	if len(result.Data) == 0 || len(result.Data) > 64 {
		return nil, standardError("invalid_image_count", true)
	}
	if e = saveStandard(observe, standardRecord{Expected: len(result.Data)}, true); e != nil {
		return nil, e
	}
	for i, v := range result.Data {
		slot := "image-" + strconv.Itoa(i)
		var resource protocol.Resource
		if v.B64JSON != "" {
			mt := "image/png"
			if output, ok := r.Parameters["output_format"].(string); ok {
				mt = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "webp": "image/webp"}[output]
			}
			resource, e = d.saveStream(ctx, r, slot, mt, base64.NewDecoder(base64.StdEncoding, strings.NewReader(v.B64JSON)), observe)
		} else if v.URL != "" {
			a, _ := CurrentModelAuthority(ctx)
			if e = saveStandard(observe, standardRecord{Slot: slot, URL: v.URL}, true); e == nil {
				resource, e = d.Results.MaterializeMedia(ctx, slotTask(a.TaskID(), slot), r.ApplicationID, v.URL, a.Check, observe)
			}
		} else {
			return nil, standardError("invalid_image_result", true)
		}
		if e != nil {
			return nil, e
		}
		resources = append(resources, resource)
	}
	if len(resources) == 0 {
		return nil, standardError("empty_image_result", true)
	}
	return json.Marshal(map[string]any{"resources": resources, "usage": result.Usage})
}
func slotTask(task, slot string) string { return videoresult.SlotID(task, slot) }

// Keep metadata parsing local; bodies and URLs never appear in public errors.
func responseMIME(h http.Header, fallback string) string {
	v, _, e := mime.ParseMediaType(h.Get("Content-Type"))
	if e != nil || v == "application/octet-stream" {
		return fallback
	}
	return v
}
