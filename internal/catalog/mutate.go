package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

type Mutation struct {
	Expected     *int64          `json:"expected_catalog_revision"`
	Name         *string         `json:"name,omitempty"`
	Kind         *string         `json:"kind,omitempty"`
	BaseURL      *string         `json:"base_url,omitempty"`
	Enabled      *bool           `json:"enabled,omitempty"`
	SupplierID   json.RawMessage `json:"supplier_id,omitempty"`
	APIKey       *string         `json:"api_key,omitempty"`
	Slug         *string         `json:"slug,omitempty"`
	Label        *string         `json:"label,omitempty"`
	Description  *string         `json:"description,omitempty"`
	Icon         *string         `json:"icon,omitempty"`
	Capabilities *[]string       `json:"capabilities,omitempty"`
	Categories   *[]string       `json:"categories,omitempty"`
}

const maxIconBytes = 128 << 10

func validIcon(icon string) bool { return len(icon) <= maxIconBytes }

func (c Catalog) conflict(ctx context.Context) error {
	v, err := c.View(ctx)
	if err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return &fault.Error{Status: 409, Code: "revision_conflict", Detail: "目录已更新，请核对后重新保存", Current: data}
}
func (c Catalog) Mutate(ctx context.Context, entity, action, id, parent string, body Mutation) (map[string]any, error) {
	if body.Expected == nil || *body.Expected < 0 {
		return nil, fault.New(422, "validation", "需要目录修订版本")
	}
	d, revision, err := c.Saved(ctx)
	if err != nil {
		return nil, err
	}
	if revision != *body.Expected {
		return nil, c.conflict(ctx)
	}
	if action != "create" && action != "update" && action != "delete" {
		return nil, fault.New(422, "validation", "配置操作无效")
	}
	resultID := id
	if resultID == "" {
		resultID = uuid.NewString()
		if entity == "provider" {
			resultID = "p-" + resultID
		}
	}
	var updateSecret *string
	secretRef := ""
	switch entity {
	case "supplier":
		index := -1
		for n, s := range d.Suppliers {
			if s.ID == id {
				index = n
				break
			}
		}
		if action != "create" && index < 0 {
			return nil, fault.New(404, "not_found", "配置项不存在")
		}
		if action == "delete" {
			d.Suppliers = append(d.Suppliers[:index], d.Suppliers[index+1:]...)
			for n := range d.Providers {
				if d.Providers[n].SupplierID != nil && *d.Providers[n].SupplierID == id {
					d.Providers[n].SupplierID = nil
				}
			}
		} else {
			if body.Name == nil || strings.TrimSpace(*body.Name) == "" || utf8.RuneCountInString(strings.TrimSpace(*body.Name)) > 120 {
				return nil, fault.New(422, "validation", "供应商名称无效")
			}
			if index >= 0 {
				d.Suppliers[index].Name = strings.TrimSpace(*body.Name)
			} else {
				d.Suppliers = append(d.Suppliers, Supplier{ID: resultID, Name: strings.TrimSpace(*body.Name), Origin: "user", ManagedFields: []string{}})
			}
		}
	case "model":
		providerIndex := -1
		modelIndex := -1
		for n, p := range d.Providers {
			if p.ID == parent {
				providerIndex = n
			}
			for index, m := range p.Models {
				if m.ID == id {
					providerIndex = n
					modelIndex = index
				}
			}
		}
		if providerIndex < 0 {
			return nil, fault.New(404, "not_found", "连接不存在")
		}
		if action != "create" && modelIndex < 0 {
			return nil, fault.New(404, "not_found", "配置项不存在")
		}
		p := &d.Providers[providerIndex]
		if action == "delete" {
			p.Models = append(p.Models[:modelIndex], p.Models[modelIndex+1:]...)
		} else {
			if body.Slug == nil || strings.TrimSpace(*body.Slug) == "" || utf8.RuneCountInString(strings.TrimSpace(*body.Slug)) > 160 {
				return nil, fault.New(422, "validation", "模型标识无效")
			}
			m := Model{ID: resultID, ProviderID: p.ID, Slug: strings.TrimSpace(*body.Slug), Enabled: true, Capabilities: []string{"chat"}, Categories: []string{}, Origin: "user", Availability: "ready", ManagedFields: []string{}}
			if modelIndex >= 0 {
				m.extra = p.Models[modelIndex].extra
				m.Icon = p.Models[modelIndex].Icon
			}
			if body.Label != nil {
				m.Label = *body.Label
			}
			if body.Description != nil {
				m.Description = *body.Description
			}
			if body.Icon != nil {
				if !validIcon(*body.Icon) {
					return nil, fault.New(422, "validation", "模型图标超过大小限制")
				}
				m.Icon = *body.Icon
			}
			if utf8.RuneCountInString(m.Label) > 160 || utf8.RuneCountInString(m.Description) > 255 {
				return nil, fault.New(422, "validation", "模型说明超过长度限制")
			}
			if body.Capabilities != nil {
				m.Capabilities = *body.Capabilities
			}
			if body.Categories != nil {
				m.Categories = *body.Categories
			}
			if body.Enabled != nil {
				m.Enabled = *body.Enabled
			}
			if modelIndex >= 0 {
				p.Models[modelIndex] = m
			} else {
				p.Models = append(p.Models, m)
			}
		}
	case "provider":
		index := -1
		for n, p := range d.Providers {
			if p.ID == id {
				index = n
				break
			}
		}
		if action != "create" && index < 0 {
			return nil, fault.New(404, "not_found", "配置项不存在")
		}
		if action == "delete" {
			d.Providers = append(d.Providers[:index], d.Providers[index+1:]...)
		} else {
			p := Provider{ID: resultID, Models: []Model{}, Enabled: true, Origin: "user", ManagedFields: []string{}}
			if index >= 0 {
				p = d.Providers[index]
			}
			if body.Name != nil {
				p.Name = *body.Name
			}
			if body.Kind != nil {
				p.Kind = *body.Kind
			}
			if body.BaseURL != nil {
				p.BaseURL = *body.BaseURL
			}
			if body.Icon != nil {
				if !validIcon(*body.Icon) {
					return nil, fault.New(422, "validation", "连接图标超过大小限制")
				}
				p.Icon = *body.Icon
			}
			if body.Enabled != nil {
				p.Enabled = *body.Enabled
			}
			if body.SupplierID != nil {
				if err := json.Unmarshal(body.SupplierID, &p.SupplierID); err != nil {
					return nil, fault.New(422, "validation", "供应商分组无效")
				}
			}
			if index >= 0 {
				d.Providers[index] = p
			} else {
				d.Providers = append(d.Providers, p)
			}
			if body.APIKey != nil && *body.APIKey != "" {
				updateSecret = body.APIKey
				secretRef = credentialReference(resultID)
			}
		}
	default:
		return nil, fault.New(422, "validation", "配置类型无效")
	}
	v, err := c.Save(ctx, d, revision, secretRef, updateSecret)
	if err != nil {
		return nil, err
	}
	if action == "delete" {
		return map[string]any{"deleted": true, "revision": v.Revision}, nil
	}
	result := map[string]any{"revision": v.Revision}
	switch entity {
	case "supplier":
		for _, s := range v.Suppliers {
			if s.ID == resultID {
				result[entity] = s
			}
		}
	case "provider":
		for _, p := range v.Providers {
			if p.ID == resultID {
				result[entity] = p
			}
		}
	case "model":
		for _, p := range v.Providers {
			for _, m := range p.Models {
				if m.ID == resultID {
					result[entity] = m
				}
			}
		}
	}
	return result, nil
}
