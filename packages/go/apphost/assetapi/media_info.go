package assetapi

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (a Content) mediaInfo(w http.ResponseWriter, r *http.Request) error {
	account, err := owner(r, false)
	if err != nil {
		return err
	}
	p, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	file, asset, err := a.Store.Content(r.Context(), account, r.PathValue("asset"))
	if err != nil {
		return err
	}
	defer file.Close()
	version, err := file.Stat()
	if err != nil {
		return err
	}
	renderer := a.Renderer
	if renderer == nil {
		renderer = mediarender.New(nil)
	}
	check := func(ctx context.Context) error { return RevalidateOriginal(ctx, p, a.Store, file, asset, version) }
	result, err := renderer.VideoInfo(r.Context(), mediarender.Source{File: file, Owner: account, AssetID: asset.ID, Kind: asset.Kind, MIME: asset.MIMEType, Revision: asset.Revision, ByteSize: asset.ByteSize, Revalidate: check})
	if err != nil {
		return err
	}
	if err = check(r.Context()); err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonio.Write(w, 200, result)
	return nil
}
