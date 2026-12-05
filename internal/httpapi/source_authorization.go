package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// SourceAuthorization exposes only the identity operations needed to assemble
// an offline import. CheckPreparing must bind the root gate to its imported
// identity receipt on every request. It never opens account business stores.
type SourceAuthorization struct {
	Identity       Identity
	CheckPreparing func(context.Context) error
	Web            http.Handler
}

func (s SourceAuthorization) Handler() http.Handler {
	// Do not inherit development sessions, first-owner creation, management
	// keys, peers or account-preparation callbacks from another assembly.
	i := Identity{Store: s.Identity.Store, Setup: s.Identity.Setup, Origin: s.Identity.Origin}
	identityRoutes := http.NewServeMux()
	i.Install(identityRoutes)
	allowed := http.NewServeMux()
	for _, pattern := range []string{
		"GET /v1/auth/bootstrap", "GET /v1/identity/me", "GET /v1/session",
		"POST /v1/identity/login", "POST /v1/auth/login", "POST /v1/identity/logout",
		"POST /v1/identity/me/password",
		"POST /v1/setup/authorizations", "GET /v1/setup/authorizations/{id}",
		"POST /v1/setup/authorizations/{id}/approve", "POST /v1/setup/authorizations/{id}/exchange",
		"POST /v1/identity/installation",
	} {
		allowed.Handle(pattern, identityRoutes)
	}
	// This is a page capability, deliberately not normal daemon readiness:
	// no instance identity, ready=true, task counts or lifecycle API is exposed.
	allowed.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		jsonio.Write(w, http.StatusOK, map[string]any{
			"runtime": "go", "mode": "source-authorization", "business_available": false,
		})
	})
	allowed.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if s.Web != nil && (r.Method == "GET" || r.Method == "HEAD") &&
			(r.URL.Path == "/" || r.URL.Path == "/auth/login" || r.URL.Path == "/setup/authorize" || strings.HasPrefix(r.URL.Path, "/assets/")) {
			s.Web.ServeHTTP(w, r)
			return
		}
		fault.Write(w, fault.New(409, "source_import_pending", "账号完整迁入尚未完成；当前仅可登录并确认应用安装授权"))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s.CheckPreparing == nil || i.Store == nil || i.Setup == nil {
			fault.Write(w, fault.New(503, "source_authorization_unavailable", "迁入授权检查未连接"))
			return
		}
		if err := s.CheckPreparing(r.Context()); err != nil {
			fault.Write(w, err)
			return
		}
		allowed.ServeHTTP(w, r)
	})
}
