package assetapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

func (a Library) installContentIdentities(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/files/content-identities", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, false)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[struct {
			AssetIDs []string `json:"asset_ids"`
		}](w, r, 64<<10)
		if err != nil {
			return err
		}
		fresh, err := projectFresh(r)
		if err != nil {
			return err
		}
		out, err := a.Store.ContentIdentities(r.Context(), id, input.AssetIDs, a.IdentityScope, fresh)
		if err != nil {
			return err
		}
		if err = fresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
