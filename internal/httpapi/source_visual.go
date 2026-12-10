package httpapi

import (
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// SourceVisualBoundary keeps unpublished assistant/integration/account UI out
// of a Visual-first daemon. Application RPC has an additional method gate after
// authenticating its application and original account.
func SourceVisualBoundary(scope *tenants.SourceVisualScope, next http.Handler) http.Handler {
	return handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := scope.Check(r.Context()); err != nil {
			return err
		}
		path := r.URL.Path
		allowed := path == "/ready" || path == "/health" ||
			path == "/v1/identity/desktop-session" ||
			publishedApplicationPath(scope, path)
		switch path {
		case "/v1/identity/introspect", "/v1/identity/revoke", "/v1/identity/directory", "/v1/identity/task-account", "/v1/identity/peer-grant", "/v1/identity/peer-verify", "/v1/identity/plugin-session", "/v1/identity/installation":
			allowed = true
		}
		if !allowed {
			return fault.New(409, "source_scope_pending", "当前仅发布视觉工坊；其他公共历史仍保留在迁入档案中")
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

func InstallSourceVisualPublication(mux *http.ServeMux, identity Identity, scope *tenants.SourceVisualScope) {
	mux.HandleFunc("POST /v1/applications/{application}/source-publication", handle(func(w http.ResponseWriter, r *http.Request) error {
		app := r.PathValue("application")
		if err := identity.applicationCredential(r, app); err != nil {
			return err
		}
		q, err := jsonio.Decode[struct {
			Bridge   string `json:"bridge_token"`
			Provider string `json:"provider_sha256"`
		}](w, r, 16<<10)
		if err != nil {
			return err
		}
		binding, err := identity.Store.VerifyInstallation(r.Context(), protocol.InstallationProof{ApplicationID: app, AccountID: scope.AccountID(), ApplicationOrigin: scope.ApplicationOriginFor(app), BridgeToken: q.Bridge})
		if err != nil {
			return err
		}
		out, err := scope.Publication(r.Context(), binding, q.Provider)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}

func publishedApplicationPath(scope *tenants.SourceVisualScope, path string) bool {
	parts := strings.Split(path, "/")
	return len(parts) >= 5 && parts[1] == "v1" && parts[2] == "applications" && scope.PublishedApplication(parts[3])
}
