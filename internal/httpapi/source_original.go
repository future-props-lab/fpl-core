package httpapi

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type SourceOriginals struct {
	Identity Identity
	Service  sourceoriginals.Service
}

func (api SourceOriginals) scope(r *http.Request) (sourceoriginals.Scope, error) {
	app := r.PathValue("application")
	if api.Identity.Store == nil {
		return sourceoriginals.Scope{}, fault.New(503, "source_original_unavailable", "迁入原件读取尚未装配")
	}
	if err := api.Identity.applicationCredential(r, app); err != nil {
		return sourceoriginals.Scope{}, err
	}
	values := r.Header.Values("X-FPL-User-Session")
	if len(values) != 1 || values[0] == "" || len(values[0]) > 256 || strings.ContainsAny(values[0], "\r\n") {
		return sourceoriginals.Scope{}, fault.New(401, "unauthorized", "需要原应用会话")
	}
	store, token, credential := api.Identity.Store, values[0], strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	original, err := store.Session(r.Context(), token, app)
	if err != nil {
		return sourceoriginals.Scope{}, err
	}
	if original.Kind != "browser" && original.Kind != "plugin" {
		return sourceoriginals.Scope{}, fault.New(403, "original_session_required", "需要原浏览器或插件会话")
	}
	scope := sourceoriginals.Scope{AccountID: original.AccountID, Application: app}
	scope.Authorize = func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := store.Client(ctx, app, credential); err != nil {
			return err
		}
		current, err := store.Session(ctx, token, app)
		if err != nil {
			return err
		}
		if current != original {
			return fault.New(403, "forbidden", "原应用会话已变化")
		}
		granted, err := store.HasGrant(ctx, original.AccountID, app)
		if err != nil {
			return err
		}
		if !granted {
			return fault.New(403, "forbidden", "应用账号授权已失效")
		}
		return nil
	}
	return scope, scope.Authorize(r.Context())
}

func (api SourceOriginals) Install(mux *http.ServeMux) {
	base := "/v1/applications/{application}/source-originals/{asset}"
	for _, content := range []bool{false, true} {
		path := base
		if content {
			path += "/content"
		}
		mux.HandleFunc("GET "+path, handle(func(w http.ResponseWriter, r *http.Request) error {
			if r.URL.RawQuery != "" || r.Header.Get("Range") != "" {
				return fault.New(422, "validation", "迁入原件读取不接受范围或额外查询")
			}
			scope, err := api.scope(r)
			if err != nil {
				return err
			}
			original, err := api.Service.Open(r.Context(), scope, r.PathValue("asset"))
			if err != nil {
				return err
			}
			defer original.File.Close()
			if err = original.Revalidate(r.Context()); err != nil {
				return err
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if !content {
				jsonio.Write(w, 200, original.Metadata)
				return nil
			}
			m := original.Metadata
			w.Header().Set("Content-Type", m.MIME)
			w.Header().Set("Content-Length", strconv.FormatInt(m.ByteSize, 10))
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": m.Filename}))
			w.Header().Set("X-FPL-Original-SHA256", m.SHA256)
			w.Header().Set("X-FPL-Original-Asset", m.AssetID)
			w.Header().Set("X-FPL-Original-Application", m.ApplicationID)
			w.WriteHeader(200)
			n, err := io.Copy(w, io.NewSectionReader(original.File, 0, m.ByteSize))
			if err != nil || n != m.ByteSize {
				panic(http.ErrAbortHandler)
			}
			if err = original.Revalidate(r.Context()); err != nil {
				panic(http.ErrAbortHandler)
			}
			return nil
		}))
	}
}
