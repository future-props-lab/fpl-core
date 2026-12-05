package httpapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

func (b Business) installResourceImports(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/resource-library/imports", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		out, err := t.Store.ResourceImports(r.Context())
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": out})
		return nil
	}))
}
