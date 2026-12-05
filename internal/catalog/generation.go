package catalog

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/generationcatalog"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// GenerationModel supplies only the current account's planning metadata. It
// does not freeze a paid request or grant access to a reference/original.
func (c Catalog) GenerationModel(ctx context.Context, q protocol.GenerationModelRequest) (protocol.GenerationModel, error) {
	var result protocol.GenerationModel
	capability := map[string]string{"image": "image_generation", "video": "video_generation"}[q.Kind]
	if capability == "" || q.ModelID == "" || utf8.RuneCountInString(q.ModelID) > 160 {
		return result, fault.New(422, "invalid_generation_model", "模型标识或生成类型无效，当前原生入口支持图像与视频")
	}
	view, err := c.View(ctx)
	if err != nil {
		return result, err
	}
	found := false
	for _, p := range view.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if m.ID != q.ModelID || !m.Enabled || !slices.Contains(m.Capabilities, capability) {
				continue
			}
			if found {
				return result, fault.New(409, "ambiguous_generation_model", "模型标识对应多个连接，需先核对目录")
			}
			// Only declared native drivers may advertise generation planning. An
			// unrelated generic text transport cannot become a media driver by label.
			if q.Kind == "image" && p.Kind != "volcengine_image" || q.Kind == "video" && p.Kind != "autodl_video" && p.Kind != "zealman_video" {
				return result, fault.New(503, "generation_driver_unavailable", "当前模型尚无已接入的原生生成执行器")
			}
			result = protocol.GenerationModel{ModelID: m.ID, ProviderID: p.ID, ProviderKind: p.Kind, ProviderName: p.Name, ModelSlug: m.Slug, ReferenceRules: generationReferenceRules(p.Kind, m.Slug)}
			found = true
		}
	}
	if !found {
		return result, fault.New(409, "generation_model_unavailable", "当前账号的生成模型不存在、已停用或用途不匹配")
	}
	if _, ok, err := generationcatalog.Template(result.ProviderKind, result.ModelSlug, false); err != nil {
		return protocol.GenerationModel{}, err
	} else if !ok {
		return protocol.GenerationModel{}, fault.New(409, "generation_model_unavailable", "当前模型未登记原生生成参数")
	}
	result.TemporaryUploadConfigured, err = c.generationUploadConfigured(ctx)
	if err != nil {
		return protocol.GenerationModel{}, err
	}

	return result, nil
}

// The source model service owns these protocol rules; applications consume the
// declaration instead of maintaining provider/workflow name switches.
func generationReferenceRules(kind, model string) protocol.GenerationReferenceRules {
	return protocol.GenerationReferenceRules{FrameConstraints: kind != "zealman_video", SupportsSubject: kind == "autodl_video" && model == "minimax_h3_zm_titim", FrameReferenceSlots: kind == "autodl_video" && model == "minimax_h3_lightx2v"}
}
