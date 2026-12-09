package catalog

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/protocol"
)

func (c Catalog) generationUploadConfigured(ctx context.Context) (bool, error) {
	cfg, err := c.Store.Config(ctx, "settings", json.RawMessage(`{}`))
	if err != nil {
		return false, err
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(cfg.Value, &settings) != nil {
		return false, fault.New(409, "settings_unavailable", "公共设置无法核验")
	}
	var endpoint string
	if raw, ok := settings["temporary_upload_url"]; ok && json.Unmarshal(raw, &endpoint) != nil {
		return false, fault.New(409, "settings_unavailable", "临时素材设置无法核验")
	}
	return endpoint != "", nil
}
func (c Catalog) GenerationOptions(ctx context.Context) (protocol.GenerationOptions, error) {
	result := protocol.GenerationOptions{Models: []protocol.GenerationOption{}}
	view, err := c.View(ctx)
	if err != nil {
		return result, err
	}
	for _, provider := range view.Providers {
		if !provider.Enabled {
			continue
		}
		for _, model := range provider.Models {
			if !model.Enabled {
				continue
			}
			if !StandardKind(provider.Kind) {
				continue
			}
			for _, kind := range []string{"image", "video"} {
				if !slices.Contains(model.Capabilities, kind+"_generation") {
					continue
				}
				row := protocol.GenerationOption{Kind: kind, Sizes: []string{}, ReferenceMIMETypes: []string{"image/png", "image/jpeg", "image/webp"}, MaxReferenceImages: 1}
				if kind == "image" {
					row.MaxReferenceImages = 16
				}
				row.ID = model.ID
				row.ProviderID = provider.ID
				row.ProviderName = provider.Name
				row.ProviderKind = provider.Kind
				row.Icon = model.Icon
				if row.Icon == "" {
					row.Icon = provider.Icon
				}
				row.Slug = model.Slug
				row.Label = model.Label
				row.Description = model.Description
				if row.Label == "" {
					row.Label = row.Slug
				}
				result.Models = append(result.Models, row)
			}
		}
	}
	return result, nil
}
