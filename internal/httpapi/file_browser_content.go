package httpapi

import (
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"net/http"
	"time"
)

func (b Business) installFileBrowserContent(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/file-library/entries/{id}/content", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		entry, err := (filebrowser.Service{Repository: t.Store}).Entry(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		file, _, err := t.Resources.Content(r.Context(), entry.ID)
		if err != nil {
			return err
		}
		defer file.Close()
		filebrowserhttp.PrepareContent(w, entry, r.URL.Query().Get("download") == "true")
		http.ServeContent(w, r, entry.Name, time.Time{}, file)
		return nil
	}))
}
