package apphost

import (
	"net/http"
	"strings"
)

// WebHandler serves a packaged SPA using the same traversal and symlink rules
// as independent applications. Unknown API paths never become an HTML success.
func WebHandler(root string) (http.Handler, error) {
	handler, err := staticHandler(root)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/__") || r.URL.Path == "/_internal" || strings.HasPrefix(r.URL.Path, "/_internal/") {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}), nil
}

// applicationWebHandler is the exact outer gate used by packaged applications.
// Only the declared internal API version reaches the provider; all other private
// internal paths remain outside SPA fallback and cannot become HTML successes.
func applicationWebHandler(root string, api http.Handler) (http.Handler, error) {
	if root == "" {
		return api, nil
	}
	static, e := WebHandler(root)
	if e != nil {
		return nil, e
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/v1" || strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/__") || p == "/_internal/v1" || strings.HasPrefix(p, "/_internal/v1/") {
			api.ServeHTTP(w, r)
			return
		}
		static.ServeHTTP(w, r)
	}), nil
}
