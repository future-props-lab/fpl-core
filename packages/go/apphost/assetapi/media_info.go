package assetapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (a Content) mediaInfo(w http.ResponseWriter, r *http.Request) error {
	account, err := owner(r, false)
	if err != nil {
		return err
	}
	src, err := a.openPreview(r, account)
	if err != nil {
		return err
	}
	defer src.File.Close()
	result, err := a.renderer().VideoInfo(r.Context(), src.Source)
	if err != nil {
		return err
	}
	if err = src.Revalidate(r.Context()); err != nil {
		return err
	}
	jsonio.Write(w, 200, result)
	return nil
}
