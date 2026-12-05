package httpapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (i Identity) installApplicationPassword(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/identity/application-reauth", handle(func(w http.ResponseWriter, r *http.Request) error {
		body, err := jsonio.Decode[struct {
			ApplicationID string `json:"application_id"`
			Session       string `json:"session"`
			Password      string `json:"password"`
		}](w, r, 16<<10)
		if err != nil {
			return err
		}
		if err = i.applicationCredential(r, body.ApplicationID); err != nil {
			return err
		}
		s, err := i.Store.Session(r.Context(), body.Session, body.ApplicationID)
		if err != nil {
			return err
		}
		if err = i.Store.ReauthenticateApplication(r.Context(), s, body.Password); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))
}
