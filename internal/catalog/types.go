// Package catalog owns user model configuration and its redacted public view.
package catalog

import "encoding/json"

type Model struct {
	ID            string   `json:"id"`
	ProviderID    string   `json:"provider_id"`
	Slug          string   `json:"slug"`
	Label         string   `json:"label"`
	Description   string   `json:"description"`
	Icon          string   `json:"icon"`
	Capabilities  []string `json:"capabilities"`
	Categories    []string `json:"categories"`
	Enabled       bool     `json:"enabled"`
	Origin        string   `json:"origin"`
	Availability  string   `json:"availability"`
	ManagedFields []string `json:"managed_fields"`
	TemplateKey   *string  `json:"template_key"`
	extra         map[string]json.RawMessage
}
type Provider struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	BaseURL       string   `json:"base_url"`
	Icon          string   `json:"icon"`
	Enabled       bool     `json:"enabled"`
	SupplierID    *string  `json:"supplier_id"`
	Models        []Model  `json:"models"`
	Origin        string   `json:"origin"`
	ManagedFields []string `json:"managed_fields"`
	TemplateKey   *string  `json:"template_key"`
	extra         map[string]json.RawMessage
}
type Supplier struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Origin        string   `json:"origin"`
	ManagedFields []string `json:"managed_fields"`
	TemplateKey   *string  `json:"template_key"`
	extra         map[string]json.RawMessage
}
type Document struct {
	Providers []Provider        `json:"providers"`
	Suppliers []Supplier        `json:"suppliers"`
	Defaults  map[string]string `json:"default_model_ids"`
	extra     map[string]json.RawMessage
}

func merge(value any, extra map[string]json.RawMessage) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	result := map[string]json.RawMessage{}
	for k, v := range extra {
		result[k] = v
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(data, &known); err != nil {
		return nil, err
	}
	for k, v := range known {
		result[k] = v
	}
	return json.Marshal(result)
}
func (m Model) MarshalJSON() ([]byte, error) { type plain Model; return merge(plain(m), m.extra) }
func (m *Model) UnmarshalJSON(data []byte) error {
	type plain Model
	if err := json.Unmarshal(data, (*plain)(m)); err != nil {
		return err
	}
	return json.Unmarshal(data, &m.extra)
}
func (p Provider) MarshalJSON() ([]byte, error) { type plain Provider; return merge(plain(p), p.extra) }
func (p *Provider) UnmarshalJSON(data []byte) error {
	type plain Provider
	if err := json.Unmarshal(data, (*plain)(p)); err != nil {
		return err
	}
	return json.Unmarshal(data, &p.extra)
}
func (s Supplier) MarshalJSON() ([]byte, error) { type plain Supplier; return merge(plain(s), s.extra) }
func (s *Supplier) UnmarshalJSON(data []byte) error {
	type plain Supplier
	if err := json.Unmarshal(data, (*plain)(s)); err != nil {
		return err
	}
	return json.Unmarshal(data, &s.extra)
}
func (d Document) MarshalJSON() ([]byte, error) { type plain Document; return merge(plain(d), d.extra) }
func (d *Document) UnmarshalJSON(data []byte) error {
	type plain Document
	if err := json.Unmarshal(data, (*plain)(d)); err != nil {
		return err
	}
	return json.Unmarshal(data, &d.extra)
}

type ModelView Model
type SupplierView Supplier
type ProviderView struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Kind          string      `json:"kind"`
	BaseURL       string      `json:"base_url"`
	Icon          string      `json:"icon"`
	Enabled       bool        `json:"enabled"`
	SupplierID    *string     `json:"supplier_id"`
	Models        []ModelView `json:"models"`
	Origin        string      `json:"origin"`
	ManagedFields []string    `json:"managed_fields"`
	TemplateKey   *string     `json:"template_key"`
	HasAPIKey     bool        `json:"has_api_key"`
	APIKeyHint    string      `json:"api_key_hint"`
}
type View struct {
	Revision  int64             `json:"revision"`
	Providers []ProviderView    `json:"providers"`
	Suppliers []SupplierView    `json:"suppliers"`
	Defaults  map[string]string `json:"default_model_ids"`
}

func publicProvider(p Provider, hasKey bool) ProviderView {
	models := make([]ModelView, 0, len(p.Models))
	for _, m := range p.Models {
		if m.ManagedFields == nil {
			m.ManagedFields = []string{}
		}
		if m.Capabilities == nil {
			m.Capabilities = []string{}
		}
		if m.Categories == nil {
			m.Categories = []string{}
		}
		models = append(models, ModelView(m))
	}
	hint := ""
	if hasKey {
		hint = "已配置"
	}
	if p.ManagedFields == nil {
		p.ManagedFields = []string{}
	}
	return ProviderView{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, Icon: p.Icon, Enabled: p.Enabled, SupplierID: p.SupplierID, Models: models, Origin: p.Origin, ManagedFields: p.ManagedFields, TemplateKey: p.TemplateKey, HasAPIKey: hasKey, APIKeyHint: hint}
}
