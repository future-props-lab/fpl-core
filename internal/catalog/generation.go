package catalog

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/generationcatalog"
	"slices"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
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
			if !StandardKind(p.Kind) {
				return result, fault.New(410, "connection_retired", "请使用兼容生成协议服务")
			}
			result = protocol.GenerationModel{ModelID: m.ID, ProviderID: p.ID, ProviderKind: p.Kind, ProviderName: p.Name, ModelSlug: m.Slug, ReferenceRules: generationReferenceRules(p.Kind, m.Slug)}
			if q.Kind == "video" {
				row, _, err := generationcatalog.StandardVideoTemplate(m.Slug)
				if err != nil {
					return result, err
				}
				if len(row.ParameterFields) > 0 {
					var caps struct {
						Modes []string `json:"supported_modes"`
					}
					if err := json.Unmarshal(row.VideoCapabilities, &caps); err != nil {
						return result, err
					}
					frames := slices.Contains(caps.Modes, "frames")
					result.ReferenceRules.FrameConstraints = frames
					result.ReferenceRules.FrameReferenceSlots = frames
				}
			}
			found = true
		}
	}
	if !found {
		return result, fault.New(409, "generation_model_unavailable", "当前账号的生成模型不存在、已停用或用途不匹配")
	}

	return result, nil
}

// The source model service owns these protocol rules; applications consume the
// declaration instead of maintaining provider/workflow name switches.
func generationReferenceRules(kind, model string) protocol.GenerationReferenceRules {
	return protocol.GenerationReferenceRules{FrameConstraints: kind != "zealman_video", SupportsSubject: kind == "autodl_video" && model == "minimax_h3_zm_titim", FrameReferenceSlots: kind == "autodl_video" && model == "minimax_h3_lightx2v"}
}
