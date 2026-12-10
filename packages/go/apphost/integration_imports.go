package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

type resourceImportAuthority interface {
	ResourceImports(context.Context, string) ([]protocol.ResourceImportReceipt, error)
}

func (h *Host) installResourceImports(mux *http.ServeMux) {
	for _, path := range []string{"/v1/core/resource-library/imports", "/v1/resource-library/imports"} {
		mux.HandleFunc("GET "+path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			core, ok := h.cfg.Core.(resourceImportAuthority)
			if !ok {
				return fault.New(503, "core_resource_imports_unavailable", "Core 资源导入回执接口未连接")
			}
			out, err := core.ResourceImports(r.Context(), p.Token)
			if err != nil {
				return err
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, map[string]any{"items": out})
			return nil
		}))
	}
}
