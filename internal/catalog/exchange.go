package catalog

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

func (c Catalog) Export(ctx context.Context) (modelconfig.Document, error) {
	d, _, err := c.Saved(ctx)
	if err != nil {
		return modelconfig.Document{}, err
	}
	out := modelconfig.Document{Format: modelconfig.Format, Version: modelconfig.Version, Suppliers: []modelconfig.Supplier{}, Providers: []modelconfig.Provider{}, Defaults: map[string]string{}}
	known := map[string]bool{}
	for _, s := range d.Suppliers {
		out.Suppliers = append(out.Suppliers, modelconfig.Supplier{ID: s.ID, Name: s.Name})
	}
	for _, p := range d.Providers {
		secret, err := c.Secret(ctx, credentialReference(p.ID))
		if err != nil {
			return modelconfig.Document{}, err
		}
		value := modelconfig.Provider{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, Enabled: p.Enabled, SupplierID: p.SupplierID, RequiresCredentials: secret != "", Models: []modelconfig.Model{}}
		for _, m := range p.Models {
			value.Models = append(value.Models, modelconfig.Model{ID: m.ID, Slug: m.Slug, Label: m.Label, Description: m.Description, Enabled: m.Enabled, Capabilities: append([]string{}, m.Capabilities...), Categories: append([]string{}, m.Categories...)})
			known[m.ID] = true
		}
		out.Providers = append(out.Providers, value)
	}
	for capability, id := range d.Defaults {
		if known[id] {
			out.Defaults[capability] = id
		}
	}
	if _, err := modelconfig.Encode(out); err != nil {
		return modelconfig.Document{}, err
	}
	return out, nil
}

type ImportResult struct {
	Catalog View                `json:"catalog"`
	Mapping modelconfig.Mapping `json:"mapping"`
}

// Import creates new local identities so an imported provider can never inherit
// an unrelated existing key by matching its file ID. No secret is read or copied.
func (c Catalog) Import(ctx context.Context, in modelconfig.ImportRequest) (ImportResult, error) {
	var out ImportResult
	if in.Expected == nil || *in.Expected < 0 || (in.Mode != "merge" && in.Mode != "replace") {
		return out, fault.New(422, "invalid_model_config", "需要当前目录修订号和明确的 merge/replace 模式")
	}
	if err := in.Document.Validate(); err != nil {
		return out, err
	}
	d, revision, err := c.Saved(ctx)
	if err != nil {
		return out, err
	}
	if revision != *in.Expected {
		return out, c.conflict(ctx)
	}
	if in.Mode == "replace" {
		d = Document{Providers: []Provider{}, Suppliers: []Supplier{}, Defaults: map[string]string{}}
	}
	out.Mapping = modelconfig.Mapping{Providers: map[string]string{}, Models: map[string]string{}, Suppliers: map[string]string{}}
	for _, s := range in.Document.Suppliers {
		id := "s-" + uuid.NewString()
		out.Mapping.Suppliers[s.ID] = id
		d.Suppliers = append(d.Suppliers, Supplier{ID: id, Name: s.Name, Origin: "user", ManagedFields: []string{}})
	}
	for _, p := range in.Document.Providers {
		id := "p-" + uuid.NewString()
		out.Mapping.Providers[p.ID] = id
		value := Provider{ID: id, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, Enabled: p.Enabled, Origin: "user", ManagedFields: []string{}, Models: []Model{}}
		if p.SupplierID != nil {
			supplier := out.Mapping.Suppliers[*p.SupplierID]
			value.SupplierID = &supplier
		}
		for _, m := range p.Models {
			modelID := uuid.NewString()
			out.Mapping.Models[m.ID] = modelID
			value.Models = append(value.Models, Model{ID: modelID, ProviderID: id, Slug: m.Slug, Label: m.Label, Description: m.Description, Enabled: m.Enabled, Capabilities: append([]string{}, m.Capabilities...), Categories: append([]string{}, m.Categories...), Origin: "user", ManagedFields: []string{}})
		}
		d.Providers = append(d.Providers, value)
	}
	if len(d.Providers) > 200 || len(d.Suppliers) > 500 {
		return ImportResult{}, fault.New(422, "invalid_model_config", "合并后模型配置数量超限")
	}
	for capability, id := range in.Document.Defaults {
		d.Defaults[capability] = out.Mapping.Models[id]
	}
	out.Catalog, err = c.Save(ctx, d, revision, "", nil)
	return out, err
}
