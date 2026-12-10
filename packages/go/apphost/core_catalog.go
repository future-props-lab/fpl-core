package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type coreCatalogAuthority interface {
	ModelCatalog(context.Context, string) (json.RawMessage, error)
	ModelCategories(context.Context, string) (json.RawMessage, error)
	MutateModelCatalog(context.Context, string, protocol.CatalogMutation) (json.RawMessage, error)
	SaveModelDefaults(context.Context, string, protocol.CatalogDefaults) (json.RawMessage, error)
}

func (h *Host) catalogAuthority() (coreCatalogAuthority, error) {
	value, ok := h.cfg.Core.(coreCatalogAuthority)
	if !ok {
		return nil, fault.New(503, "core_catalog_unavailable", "Core 模型目录接口未连接")
	}
	return value, nil
}
func (h *Host) installCoreCatalog(mux *http.ServeMux) {
	h.installModelConfig(mux)
	for _, categories := range []bool{false, true} {
		path := "GET /v1/core/model-providers"
		if categories {
			path = "GET /v1/core/model-categories"
		}
		mux.HandleFunc(path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			core, err := h.catalogAuthority()
			if err != nil {
				return err
			}
			var result json.RawMessage
			if categories {
				result, err = core.ModelCategories(r.Context(), p.Token)
			} else {
				result, err = core.ModelCatalog(r.Context(), p.Token)
			}
			if err != nil {
				return err
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, result)
			return nil
		}))
	}
	for _, route := range []struct{ pattern, entity, action, id, parent string }{
		{"POST /v1/core/model-providers", "provider", "create", "", ""},
		{"PATCH /v1/core/model-providers/{provider}", "provider", "update", "provider", ""},
		{"DELETE /v1/core/model-providers/{provider}", "provider", "delete", "provider", ""},
		{"POST /v1/core/model-providers/{provider}/enabled", "provider", "update", "provider", ""},
		{"POST /v1/core/model-providers/{provider}/models", "model", "create", "", "provider"},
		{"PATCH /v1/core/model-entries/{model}", "model", "update", "model", ""},
		{"DELETE /v1/core/model-entries/{model}", "model", "delete", "model", ""},
		{"POST /v1/core/model-suppliers", "supplier", "create", "", ""},
		{"PATCH /v1/core/model-suppliers/{supplier}", "supplier", "update", "supplier", ""},
		{"DELETE /v1/core/model-suppliers/{supplier}", "supplier", "delete", "supplier", ""},
	} {
		mux.HandleFunc(route.pattern, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			core, err := h.catalogAuthority()
			if err != nil {
				return err
			}
			var input json.RawMessage
			if r.Method == "DELETE" {
				expected, err := strconv.ParseInt(r.URL.Query().Get("expected_catalog_revision"), 10, 64)
				if err != nil || expected < 0 {
					return fault.New(422, "validation", "需要目录修订版本")
				}
				input, _ = json.Marshal(map[string]int64{"expected_catalog_revision": expected})
			} else {
				input, err = jsonio.Decode[json.RawMessage](w, r, 2<<20)
				if err != nil {
					return err
				}
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			result, err := core.MutateModelCatalog(r.Context(), p.Token, protocol.CatalogMutation{Entity: route.entity, Action: route.action, ID: r.PathValue(route.id), Parent: r.PathValue(route.parent), Input: input})
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, result)
			return nil
		}))
	}
	mux.HandleFunc("PUT /v1/core/model-catalog/defaults", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, err := h.catalogAuthority()
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[protocol.CatalogDefaults](w, r, 2<<20)
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		result, err := core.SaveModelDefaults(r.Context(), p.Token, input)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
