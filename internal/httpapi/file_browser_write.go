package httpapi

import (
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

func (b Business) installFileBrowserWrites(mux *http.ServeMux) {
	for _, route := range filebrowserhttp.WriteRoutes("/v1/file-library") {
		mux.HandleFunc(route.Pattern, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
			}
			change, err := filebrowserhttp.DecodeMutation(w, r, route)
			if err != nil {
				return err
			}
			out, err := (filebrowser.WriteService{Repository: t.Store}).Mutate(r.Context(), change)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
