package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
	"strconv"
)

// Configuration is account-owned. Ordinary users retain configuration.manage;
// a service credential or plugin session is never promoted into a browser.
func (b Business) integrationConfiguration(r *http.Request) (*tenants.Tenant, integrations.Configuration, error) {
	t, access, err := b.fileImportTenant(r)
	if err != nil {
		return nil, integrations.Configuration{}, err
	}
	check := func(ctx context.Context) error {
		if err := access(ctx); err != nil {
			return err
		}
		if app := r.PathValue("application"); app != "" {
			s, err := b.Identity.Store.Session(ctx, r.Header.Get("X-FPL-User-Session"), app)
			if err != nil {
				return err
			}
			return b.Identity.Store.RequireApplicationBrowser(ctx, s)
		}
		s, err := b.Identity.Current(r.WithContext(ctx), false)
		if err != nil {
			return err
		}
		if s.Kind != "browser" {
			return fault.New(403, "browser_session_required", "配置管理需要原浏览器会话，请重新登录")
		}
		return nil
	}
	if err = check(r.Context()); err != nil {
		return nil, integrations.Configuration{}, err
	}
	if t.Integrations == nil {
		return nil, integrations.Configuration{}, fault.New(503, "integrations_unavailable", "集成存储未显式初始化")
	}
	return t, integrations.Configuration{Repository: t.Integrations, Cipher: t.Cipher, Authorize: check}, nil
}
func (b Business) installIntegrationConfiguration(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations", "/v1/applications/{application}/integrations"} {
		mux.HandleFunc("GET "+prefix+"/mcp/{id}/tools", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, service, err := b.integrationConfiguration(r)
			if err != nil {
				return err
			}
			out, err := t.Integrations.MCPTools(r.Context(), r.PathValue("id"))
			if err != nil {
				return err
			}
			if err = service.Authorize(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
		for _, kind := range []string{"tool-apis", "mcp", "skills"} {
			for _, route := range []struct{ method, action, suffix string }{{"POST", "create", ""}, {"PATCH", "update", "/{id}"}, {"DELETE", "delete", "/{id}"}} {
				if kind == "skills" && route.action == "create" {
					continue
				}
				mux.HandleFunc(route.method+" "+prefix+"/"+kind+route.suffix, handle(func(w http.ResponseWriter, r *http.Request) error {
					_, service, err := b.integrationConfiguration(r)
					if err != nil {
						return err
					}
					var raw json.RawMessage
					if route.method == "DELETE" {
						expected, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
						if err != nil || expected < 0 {
							return fault.New(422, "invalid_integration", "集成修订无效")
						}
						raw, _ = json.Marshal(map[string]int64{"expected_revision": expected})
					} else {
						raw, err = jsonio.Decode[json.RawMessage](w, r, 2<<20)
						if err != nil {
							return err
						}
					}
					out, err := service.Mutate(r.Context(), kind, route.action, r.PathValue("id"), raw)
					if err != nil {
						return err
					}
					status := 200
					if route.action == "create" {
						status = 201
					}
					jsonio.Write(w, status, out)
					return nil
				}))
			}
		}
		for _, kind := range []string{"tool-apis", "mcp", "skills"} {
			mux.HandleFunc("GET "+prefix+"/"+kind+"/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
				t, service, err := b.integrationConfiguration(r)
				if err != nil {
					return err
				}
				out, err := t.Integrations.Record(r.Context(), kind, r.PathValue("id"))
				if err != nil {
					return err
				}
				if err = service.Authorize(r.Context()); err != nil {
					return err
				}
				if sensitive, _ := out["sensitive_result"].(bool); sensitive && out["status_message"] != "" {
					out["status_message"] = "敏感服务详情已隐藏"
				}
				jsonio.Write(w, 200, out)
				return nil
			}))
		}
	}
}
