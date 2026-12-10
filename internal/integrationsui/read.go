// Package integrationsui owns public read projections, never external execution.
package integrationsui

import (
	"context"
	_ "embed"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"maps"
	"sync"
)

//go:embed read-schema.json
var schema []byte
var bundle = sync.OnceValues(func() (*contract.Bundle, error) { return contract.New(schema) })

type Records struct {
	Items    []map[string]any `json:"items"`
	Recent   []map[string]any `json:"recent"`
	Tertiary int              `json:"tertiary"`
}
type Repository interface {
	IntegrationRecords(context.Context, string) (Records, error)
	IntegrationValidationAttempts(context.Context, int) (protocol.ValidationAttempts, error)
}
type Service struct{ Repository Repository }

func (s Service) Catalog(ctx context.Context, kind string) (json.RawMessage, error) {
	model := map[string]string{"tool-apis": "ToolApiCatalogOut", "mcp": "McpCatalogOut", "skills": "SkillCatalogOut"}[kind]
	if model == "" {
		return nil, fault.New(404, "not_found", "集成目录不存在")
	}
	records, err := s.Repository.IntegrationRecords(ctx, kind)
	if err != nil {
		return nil, err
	}
	if records.Items == nil || records.Recent == nil {
		return nil, fault.New(503, "integration_store_unavailable", "集成记录不完整")
	}
	records.Items = append([]map[string]any{}, records.Items...)
	primary, failed, draft := 0, 0, 0
	for i, source := range records.Items {
		item := maps.Clone(source)
		records.Items[i] = item
		if item["status"] == "failed" {
			failed++
		}
		enabled, _ := item["enabled"].(bool)
		if kind == "mcp" {
			if item["status"] == "healthy" {
				primary++
			}
		} else if enabled {
			primary++
		} else {
			draft++
		}
		if sensitive, _ := item["sensitive_result"].(bool); sensitive && item["status_message"] != "" {
			item["status_message"] = "敏感服务详情已隐藏"
		}
	}
	var out any = map[string]any{"items": records.Items, "overview": map[string]any{"primary_count": primary, "failed_count": failed, "tertiary_count": records.Tertiary, "recent": records.Recent}}
	if kind == "skills" {
		out = map[string]any{"items": records.Items, "enabled_count": primary, "draft_count": draft, "version_count": records.Tertiary}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	b, err := bundle()
	if err != nil {
		return nil, err
	}
	return b.Project(model, raw)
}
func (s Service) Attempts(ctx context.Context, offset int) (json.RawMessage, error) {
	if offset < 0 {
		return nil, fault.New(422, "validation", "检查记录分页无效")
	}
	out, err := s.Repository.IntegrationValidationAttempts(ctx, offset)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	b, err := bundle()
	if err != nil {
		return nil, err
	}
	return b.Project("ValidationAttemptListOut", raw)
}
