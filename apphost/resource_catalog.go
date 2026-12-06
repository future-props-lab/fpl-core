package apphost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"path"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type resourceCatalogAuthority interface {
	ResourceCatalog(context.Context, string, string, any) (json.RawMessage, error)
}

func (h *Host) installResourceCatalog(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1", "/v1/core"} {
		for _, route := range []struct {
			method, path, operation string
			write                   bool
		}{
			{"GET", "/resource-sources", "sources", false}, {"POST", "/resource-sources", "add-source", true},
			{"DELETE", "/resource-sources/{source}", "remove-source", true}, {"GET", "/resource-sources/{source}/catalog", "catalog", false},
			{"POST", "/resource-sources/{source}/refresh", "refresh", true}, {"GET", "/resource-sources/{source}/items/{item}", "detail", false},
			{"GET", "/resource-sources/{source}/items/{item}/file", "file", false},
		} {
			mux.HandleFunc(route.method+" "+prefix+route.path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
				principal, e := h.authenticate(r)
				if e != nil {
					return e
				}
				core, ok := h.cfg.Core.(resourceCatalogAuthority)
				if !ok {
					return fault.New(503, "resource_catalog_unavailable", "Core 资源库接口未连接")
				}
				q := map[string]any{}
				if route.operation == "add-source" {
					q, e = jsonio.Decode[map[string]any](w, r, 8<<10)
					if e != nil {
						return e
					}
				} else {
					for k, v := range map[string]string{"source_id": r.PathValue("source"), "resource_key": r.PathValue("item"), "revision": r.URL.Query().Get("revision"), "path": r.URL.Query().Get("path")} {
						if v != "" {
							q[k] = v
						}
					}
				}
				out, e := core.ResourceCatalog(r.Context(), principal.Token, route.operation, q)
				if e != nil {
					return e
				}
				if e = principal.Refresh(r.Context()); e != nil {
					return e
				}
				if route.operation == "file" {
					var encoded struct {
						Data string `json:"data_base64"`
					}
					if json.Unmarshal(out, &encoded) != nil {
						return fault.New(503, "resource_catalog_invalid", "资源内容返回格式无效")
					}
					raw, e := base64.StdEncoding.DecodeString(encoded.Data)
					if e != nil {
						return e
					}
					contentType := mime.TypeByExtension(path.Ext(r.URL.Query().Get("path")))
					if contentType == "" || path.Ext(r.URL.Query().Get("path")) == ".svg" {
						contentType = "application/octet-stream"
					}
					w.Header().Set("Content-Security-Policy", "sandbox")
					w.Header().Set("X-Content-Type-Options", "nosniff")
					w.Header().Set("Content-Type", contentType)
					w.Write(raw)
					return nil
				}
				jsonio.Write(w, 200, out)
				return nil
			}))
		}
	}
}
