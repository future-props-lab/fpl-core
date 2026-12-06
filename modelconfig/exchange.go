// Package modelconfig defines the versioned, credential-free configuration
// exchange shared by independently stored workshop model catalogues.
package modelconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const Format = "fpl-model-config"
const Version = 1
const MaximumBytes = 2 << 20

type Document struct {
	Format              string            `json:"format"`
	Version             int               `json:"version"`
	CredentialsIncluded bool              `json:"credentials_included"`
	Suppliers           []Supplier        `json:"suppliers"`
	Providers           []Provider        `json:"providers"`
	Defaults            map[string]string `json:"default_model_ids"`
}
type Supplier struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Provider struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Kind                string  `json:"kind"`
	BaseURL             string  `json:"base_url"`
	Enabled             bool    `json:"enabled"`
	SupplierID          *string `json:"supplier_id"`
	RequiresCredentials bool    `json:"requires_credentials"`
	Models              []Model `json:"models"`
}
type Model struct {
	ID           string   `json:"id"`
	Slug         string   `json:"slug"`
	Label        string   `json:"label"`
	Description  string   `json:"description"`
	Enabled      bool     `json:"enabled"`
	Capabilities []string `json:"capabilities"`
	Categories   []string `json:"categories"`
}
type ImportRequest struct {
	Expected *int64   `json:"expected_catalog_revision"`
	Mode     string   `json:"mode"`
	Document Document `json:"document"`
}
type Mapping struct {
	Providers map[string]string `json:"providers"`
	Models    map[string]string `json:"models"`
	Suppliers map[string]string `json:"suppliers"`
}

func invalid() error {
	return fault.New(422, "invalid_model_config", "模型配置文件格式或范围无效；未更改本地配置")
}

func (d *Document) UnmarshalJSON(raw []byte) error {
	if len(raw) > MaximumBytes {
		return invalid()
	}
	// Reject duplicate object members before the typed decoder can replace one.
	tokens := json.NewDecoder(bytes.NewReader(raw))
	tokens.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 16 {
			return invalid()
		}
		token, err := tokens.Token()
		if err != nil {
			return invalid()
		}
		switch token {
		case json.Delim('{'):
			seen := map[string]bool{}
			for tokens.More() {
				key, err := tokens.Token()
				s, ok := key.(string)
				s = strings.ToLower(s)
				if err != nil || !ok || seen[s] {
					return invalid()
				}
				seen[s] = true
				if err = walk(depth + 1); err != nil {
					return err
				}
			}
			end, err := tokens.Token()
			if err != nil || end != json.Delim('}') {
				return invalid()
			}
		case json.Delim('['):
			for tokens.More() {
				if err = walk(depth + 1); err != nil {
					return err
				}
			}
			end, err := tokens.Token()
			if err != nil || end != json.Delim(']') {
				return invalid()
			}
		}
		return nil
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := tokens.Token(); err != io.EOF {
		return invalid()
	}
	type plain Document
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil {
		return invalid()
	}
	*d = Document(value)
	return d.Validate()
}

func (d Document) Validate() error {
	if d.Format != Format || d.Version != Version || d.CredentialsIncluded || d.Providers == nil || d.Suppliers == nil || d.Defaults == nil || len(d.Providers) > 200 || len(d.Suppliers) > 500 || len(d.Defaults) > 128 {
		return invalid()
	}
	validID := func(s string) bool { return strings.TrimSpace(s) == s && s != "" && len(s) <= 200 }
	suppliers, providers, models := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, s := range d.Suppliers {
		if !validID(s.ID) || s.Name == "" || len(s.Name) > 480 || suppliers[s.ID] {
			return invalid()
		}
		suppliers[s.ID] = true
	}
	for _, p := range d.Providers {
		if !validID(p.ID) || providers[p.ID] || p.Name == "" || len(p.Name) > 480 || len(p.Kind) > 80 || len(p.BaseURL) > 1024 || p.Models == nil || len(p.Models) > 500 {
			return invalid()
		}
		providers[p.ID] = true
		if p.SupplierID != nil && !suppliers[*p.SupplierID] {
			return invalid()
		}
		if p.BaseURL != "" {
			u, err := url.Parse(p.BaseURL)
			if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fault.New(422, "invalid_model_config", "模型配置地址不能携带凭据、查询参数或片段")
			}
		}
		for _, m := range p.Models {
			if !validID(m.ID) || models[m.ID] || m.Slug == "" || len(m.Slug) > 640 || len(m.Label) > 480 || len(m.Description) > 48000 || len(m.Capabilities) > 32 || len(m.Categories) > 32 {
				return invalid()
			}
			models[m.ID] = true
		}
	}
	if len(models) > 5000 {
		return invalid()
	}
	for capability, id := range d.Defaults {
		if capability == "" || len(capability) > 80 || !models[id] {
			return invalid()
		}
	}
	raw, err := json.Marshal(d)
	if err != nil || len(raw) > MaximumBytes {
		return invalid()
	}
	return nil
}

// Encode validates before producing an ordinary shareable JSON document.
func Encode(d Document) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(raw) > MaximumBytes {
		return nil, invalid()
	}
	return append(raw, '\n'), nil
}
func Decode(raw []byte) (Document, error) {
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return Document{}, fmt.Errorf("模型配置不可导入: %w", err)
	}
	return d, nil
}
