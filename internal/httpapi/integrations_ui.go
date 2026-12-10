package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/integrationsui"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
	"strconv"
)

func (b Business) installIntegrationsUI(mux *http.ServeMux) {
	b.installIntegrationConfiguration(mux)
	b.installIntegrationExecution(mux)
	b.installSkillReads(mux)
	for _, kind := range []string{"tool-apis", "mcp", "skills"} {
		mux.HandleFunc("GET /v1/integrations/"+kind, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
			}
			out, err := (integrationsui.Service{Repository: t.Store}).Catalog(r.Context(), kind)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
	mux.HandleFunc("GET /v1/integrations/validation-attempts", handle(func(w http.ResponseWriter, r *http.Request) error {
		offset, err := integrationOffset(r)
		if err != nil {
			return err
		}
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		out, err := (integrationsui.Service{Repository: t.Store}).Attempts(r.Context(), offset)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
func integrationOffset(r *http.Request) (int, error) {
	if !r.URL.Query().Has("offset") {
		return 0, nil
	}
	n, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || n < 0 {
		return 0, fault.New(422, "validation", "检查记录分页无效")
	}
	return n, nil
}
func integrationsUIRPC(ctx context.Context, t *tenants.Tenant, r rpcRequest) (any, bool, error) {
	if r.Method != "integrations.catalog" && r.Method != "integrations.validation-attempts" {
		return nil, false, nil
	}
	q, err := rpcParams[protocol.IntegrationRead](r.Params)
	if err != nil {
		return nil, true, err
	}
	service := integrationsui.Service{Repository: t.Store}
	if r.Method == "integrations.catalog" {
		out, err := service.Catalog(ctx, q.Kind)
		return out, true, err
	}
	out, err := service.Attempts(ctx, q.Offset)
	return out, true, err
}
