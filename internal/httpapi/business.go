package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/assistantturn"
	"github.com/future-props-lab/fpl-core/internal/bridges"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Business resolves private storage from a fresh authenticated Core account.
type Business struct {
	Identity     Identity
	Tenants      *tenants.Manager
	Agents       *codeagents.Runtime
	Turns        *assistantturn.Manager
	Actions      *assistantaction.Manager
	AdmitRPC     func(context.Context, string, string, string) error
	SourceVisual *tenants.SourceVisualScope
}

func (b Business) tenant(r *http.Request) (*tenants.Tenant, error) {
	return b.tenantAccess(r, r.Method != "GET" && r.Method != "HEAD")
}

// Governance always uses Current. Business requests may use an owner-bound
// management key only when no Core session cookie was supplied.
func (b Business) accountAccess(r *http.Request, writing bool) (identity.Account, error) {
	if _, err := r.Cookie("core_session"); err == nil {
		s, err := b.Identity.Current(r, false)
		if err != nil {
			return identity.Account{}, err
		}
		return b.Identity.Store.Account(r.Context(), s.AccountID)
	}
	authorization := strings.Fields(r.Header.Get("Authorization"))
	if len(authorization) != 2 || !strings.EqualFold(authorization[0], "Bearer") || b.Identity.Keys == nil {
		return identity.Account{}, fault.New(401, "unauthorized", "请先登录或提供管理密钥")
	}
	authority, err := b.Identity.Keys.Authenticate(r.Context(), authorization[1], writing)
	if err != nil {
		return identity.Account{}, err
	}
	*r = *r.WithContext(taskstore.WithCredential(r.Context(), authority.KeyID))
	return authority.Account, nil
}

func (b Business) tenantAccess(r *http.Request, writing bool) (*tenants.Tenant, error) {
	a, err := b.accountAccess(r, writing)
	if err != nil {
		return nil, err
	}
	return b.Tenants.Open(r.Context(), a)
}
func (b Business) Install(mux *http.ServeMux) *bridges.Hub {
	hub := bridges.New()
	b.installBridges(mux, hub)
	b.installLifecycle(mux)
	b.installCatalog(mux)
	b.installResources(mux)
	b.installFileBrowser(mux)
	b.installIntegrationsUI(mux)
	b.installAssistant(mux)
	b.installCodeAgents(mux)
	b.installResourceImports(mux)
	b.installTasks(mux)
	b.installRPC(mux)
	return hub
}
func (b Business) installCatalog(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/model-providers", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		v, err := t.Catalog.View(r.Context())
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, v)
		return nil
	}))
	mux.HandleFunc("GET /v1/model-categories", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := b.accountAccess(r, false); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": catalog.Categories()})
		return nil
	}))
	for _, route := range []struct{ pattern, entity, action, id, parent string }{
		{"POST /v1/model-providers", "provider", "create", "", ""},
		{"PATCH /v1/model-providers/{provider_id}", "provider", "update", "provider_id", ""},
		{"DELETE /v1/model-providers/{provider_id}", "provider", "delete", "provider_id", ""},
		{"POST /v1/model-providers/{provider_id}/enabled", "provider", "update", "provider_id", ""},
		{"POST /v1/model-providers/{provider_id}/models", "model", "create", "", "provider_id"},
		{"PATCH /v1/model-entries/{model_id}", "model", "update", "model_id", ""},
		{"DELETE /v1/model-entries/{model_id}", "model", "delete", "model_id", ""},
		{"POST /v1/model-suppliers", "supplier", "create", "", ""},
		{"PATCH /v1/model-suppliers/{supplier_id}", "supplier", "update", "supplier_id", ""},
		{"DELETE /v1/model-suppliers/{supplier_id}", "supplier", "delete", "supplier_id", ""},
	} {
		mux.HandleFunc(route.pattern, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
			}
			var body catalog.Mutation
			if r.Method != "DELETE" {
				body, err = jsonio.Decode[catalog.Mutation](w, r, 2<<20)
				if err != nil {
					return err
				}
			}
			if body.Expected == nil && r.URL.Query().Has("expected_catalog_revision") {
				v, err := strconv.ParseInt(r.URL.Query().Get("expected_catalog_revision"), 10, 64)
				if err != nil {
					return fault.New(422, "validation", "目录修订版本无效")
				}
				body.Expected = &v
			}
			result, err := t.Catalog.Mutate(r.Context(), route.entity, route.action, r.PathValue(route.id), r.PathValue(route.parent), body)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, result)
			return nil
		}))
	}
	mux.HandleFunc("PUT /v1/model-catalog/defaults", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		body, err := jsonio.Decode[protocol.CatalogDefaults](w, r, 2<<20)
		if err != nil {
			return err
		}
		v, err := t.Catalog.SetDefaults(r.Context(), body.Defaults, body.Expected)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, v)
		return nil
	}))
}
