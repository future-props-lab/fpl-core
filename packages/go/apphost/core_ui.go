package apphost

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// The embedded shell uses the application's authenticated session. It does not
// borrow a Core browser cookie or read identity/catalog databases locally.
func (h *Host) installCoreUI(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/core/identity/me", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"account": p.Account, "permissions": protocol.PermissionKeys(p.Account.Role)})
		return nil
	}))
	// The previous independent application gateway exposes a local-browser
	// capability here; it is not a claim that an automation engine is installed.
	for _, path := range []string{"GET /v1/automation/runtime", "GET /v1/core/automation/runtime"} {
		mux.HandleFunc(path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, map[string]bool{"local_browser": p.Actor.Local})
			return nil
		}))
	}
	h.installCoreRPC(mux)
	h.installCoreTasks(mux)
	h.installCoreMedia(mux)
	h.installCoreCatalog(mux)
	h.installApplicationPassword(mux)
	h.installCodeAgents(mux)
	h.installFileBrowser(mux)
	h.installIntegrationsUI(mux)
	h.installAssistant(mux)
	h.installResourceImports(mux)
	h.installResourceCatalog(mux)
}
