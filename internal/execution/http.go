package execution

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/protocol"
)

type HTTPDriver struct {
	Catalog   catalog.Catalog
	Resources *resources.Library
	Results   *videoresult.Stager
	client    *http.Client
}

func NewHTTPDriver(c catalog.Catalog, resources *resources.Library) *HTTPDriver {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 45 * time.Second
	return &HTTPDriver{Catalog: c, Resources: resources, client: &http.Client{Transport: transport, Timeout: time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (d *HTTPDriver) Validate(r protocol.Execution, c catalog.Connection) error {
	if c.Kind == "a2a" && r.Kind == "agent" && len(r.Tools) == 0 {
		_, err := catalog.NormalizeURL(c.BaseURL)
		return err
	}
	if !catalog.StandardKind(c.Kind) || r.Kind != "model" {
		return fault.New(422, "unsupported_execution", "请选择符合协议的模型服务")
	}
	if !slices.Contains([]string{"chat", "vision", "tools", "image_generation", "speech_synthesis", "speech_recognition", "audio_generation", "video_generation"}, r.Capability) {
		return fault.New(422, "unsupported_execution", "服务未声明此接口能力")
	}
	if r.Capability == "speech_recognition" && len(r.ResourceIDs) != 1 {
		return fault.New(422, "validation", "请选择一个待转写音频")
	}
	if !slices.Contains([]string{"chat", "vision", "tools", "audio_generation"}, r.Capability) && (len(r.Messages) > 0 || len(r.Tools) > 0) {
		return fault.New(422, "unsupported_content_layout", "此生成接口使用 prompt 和 resource_ids；不接受会话消息或工具定义")
	}
	_, err := catalog.NormalizeURL(c.BaseURL)
	return err
}
func (d *HTTPDriver) ValidateContext(ctx context.Context, r protocol.Execution, c catalog.Connection) error {
	if e := d.Validate(r, c); e != nil {
		return e
	}
	ids := append([]string(nil), r.ResourceIDs...)
	for _, m := range r.Messages {
		ids = append(ids, m.ResourceIDs...)
		for _, p := range m.Parts {
			if p.ResourceID != "" {
				ids = append(ids, p.ResourceID)
			}
		}
	}
	total := int64(0)
	limit := int64(20 << 20)
	if r.Capability == "speech_recognition" {
		limit = protocol.MaxTranscriptionBytes
	}
	for _, id := range ids {
		f, info, e := d.inputResource(ctx, r.ApplicationID, id)
		if e != nil {
			return e
		}
		f.Close()
		total += info.ByteSize
		if total > limit {
			return fault.New(413, "input_too_large", "输入素材总大小超过此接口限制")
		}
	}
	return nil
}

func (d *HTTPDriver) Execute(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit) (json.RawMessage, error) {
	return d.executeStandard(ctx, r, c, emit, nil)
}
