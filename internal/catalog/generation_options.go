package catalog

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/generationcatalog"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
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
	configured, err := c.generationUploadConfigured(ctx)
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
			row, ok, err := generationcatalog.Template(provider.Kind, model.Slug, configured)
			if err != nil {
				return result, err
			}
			if !ok || !slices.Contains(model.Capabilities, row.Kind+"_generation") {
				continue
			}
			row.ID = model.ID
			row.ProviderID = provider.ID
			row.ProviderName = provider.Name
			row.ProviderKind = provider.Kind
			row.Slug = model.Slug
			row.Label = model.Label
			row.Description = model.Description
			if row.Label == "" {
				row.Label = row.Slug
			}
			result.Models = append(result.Models, row)
		}
	}
	return result, nil
}
