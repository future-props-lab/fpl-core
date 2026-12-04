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
		if r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/__") {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}), nil
}
