package httpapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (i Identity) installFirstAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/auth/bootstrap", handle(func(w http.ResponseWriter, r *http.Request) error {
		pending, err := i.Store.NeedsFirstAdmin(r.Context())
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, map[string]bool{"needs_setup": pending})
		return nil
	}))
	mux.HandleFunc("POST /v1/auth/bootstrap", handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := i.browser(r); err != nil {
			return err
		}
		if i.BootstrapUnused == nil || i.BootstrapPrepare == nil {
			return fault.New(503, "bootstrap_unavailable", "账号存储检查与准备端口未连接")
		}
		// Existing loopback cookies may belong to a previous installation or
		// another port. They confer no authority; only the one-use proof does.
		if r.Header.Get("Authorization") != "" {
			return fault.New(403, "bootstrap_proof_required", "首账号引导只接受独立的一次性证明")
		}
		q, err := jsonio.Decode[identity.FirstAdminRequest](w, r, 16384)
		if err != nil {
			return err
		}
		c, err := i.Store.BootstrapFirstAdmin(r.Context(), q, requestIP(r), i.BootstrapUnused, i.BootstrapPrepare)
		if err != nil {
			return err
		}
		cookies(w, c)
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, map[string]any{"csrf": c.CSRF, "owner": c.Account})
		return nil
	}))
}
