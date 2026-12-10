package catalog

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/generationcatalog"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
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
			if slices.Contains(model.Capabilities, "speech_synthesis") {
				fields, ok, err := generationcatalog.StandardSpeechFields(model.Slug)
				if err != nil {
					return result, err
				}
				if ok {
					result.ParameterModels = append(result.ParameterModels, protocol.GenerationOption{ID: model.ID, ProviderID: provider.ID, ProviderName: provider.Name, Kind: "speech_synthesis", Slug: model.Slug, Label: model.Label, ParameterFields: fields})
				}
			}
			for _, kind := range []string{"image", "video"} {
				if !slices.Contains(model.Capabilities, kind+"_generation") {
					continue
				}
				row := protocol.GenerationOption{Kind: kind, Sizes: []string{}, ReferenceMIMETypes: []string{}}
				if kind == "image" {
					if declared, ok, err := generationcatalog.Template("volcengine_image", model.Slug, true); err != nil {
						return result, err
					} else if ok {
						row = declared
					}
				} else if declared, ok, err := generationcatalog.StandardVideoTemplate(model.Slug); err != nil {
					return result, err
				} else if ok {
					row = declared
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
