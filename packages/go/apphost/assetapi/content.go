package assetapi

import (
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type Content struct {
	Store    *assets.Store
	Renderer *mediarender.Renderer
}

func (a Content) serve(w http.ResponseWriter, r *http.Request, download bool) error {
	account, err := owner(r, false)
	if err != nil {
		return err
	}
	if download && utf8.RuneCountInString(r.URL.Query().Get("download_name")) > 255 {
		return fault.New(422, "validation_error", "下载名称不能超过 255 个字符")
	}
	file, asset, err := a.Store.Content(r.Context(), account, r.PathValue("asset"))
	if err != nil {
		return err
	}
	defer file.Close()
	if !download && r.URL.Query().Has("project_id") {
		if !asset.ProjectID.Valid || asset.ProjectID.String != r.URL.Query().Get("project_id") || asset.MIMEType != "model/gltf-binary" {
			return fault.New(404, "not_found", "项目模型不存在")
		}
	}
	kind, name := "inline", asset.OriginalFilename
	if download {
		kind = "attachment"
		name = r.URL.Query().Get("download_name")
		if name == "" {
			name = asset.DisplayName
		}
		extension := filepath.Ext(asset.OriginalFilename)
		name = textutil.Trim(name)
		if len(name) > len(extension) && strings.HasSuffix(strings.ToLower(name), strings.ToLower(extension)) {
			name = textutil.Trim(name[:len(name)-len(extension)])
		}
		name = strings.NewReplacer("/", "-", `\`, "-").Replace(name)
		if name == "" {
			name = strings.TrimSuffix(asset.OriginalFilename, extension)
		}
		if name == "" {
			name = "download"
		}
		name += extension
	}
	w.Header().Set("Content-Type", asset.MIMEType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(kind, map[string]string{"filename": name}))
	w.Header().Set("X-Fpl-File-Revision", fmt.Sprint(asset.Revision))
	w.Header().Set("X-Fpl-File-Kind", asset.Kind)
	if asset.MIMEType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	http.ServeContent(w, r, asset.OriginalFilename, time.Time{}, file)
	return nil
}
func (a Content) Install(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/files/{asset}/preview", wrap(a.preview))
	mux.HandleFunc("GET /v1/files/{asset}/media-info", wrap(a.mediaInfo))
	mux.HandleFunc("GET /v1/files/{asset}/thumbnail", wrap(a.thumbnail))
	mux.HandleFunc("GET /v1/files/{asset}/content", wrap(func(w http.ResponseWriter, r *http.Request) error { return a.serve(w, r, false) }))
	mux.HandleFunc("GET /v1/files/{asset}/download", wrap(func(w http.ResponseWriter, r *http.Request) error { return a.serve(w, r, true) }))
}
