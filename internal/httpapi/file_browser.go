package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

func (b Business) installFileBrowser(mux *http.ServeMux) {
	b.installFileBrowserContent(mux)
	b.installFileBrowserExport(mux)
	b.installFileBrowserWrites(mux)
	b.installFileBrowserImports(mux)
	mux.HandleFunc("GET /v1/file-library", handle(func(w http.ResponseWriter, r *http.Request) error {
		q, err := protocol.ParseLibraryQuery(r.URL.Query())
		if err != nil {
			return err
		}
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		out, err := (filebrowser.Service{Repository: t.Store}).Page(r.Context(), q)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET /v1/file-library/folders", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		out, err := t.Store.FileBrowserFolders(r.Context())
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": out})
		return nil
	}))
}
func fileBrowserRPC(ctx context.Context, t *tenants.Tenant, r rpcRequest) (any, bool, error) {
	switch r.Method {
	case "file-library.export-plan":
		q, err := rpcParams[protocol.LibraryExportQuery](r.Params)
		if err != nil {
			return nil, true, err
		}
		out, err := (filebrowser.ExportService{Repository: t.Store}).Plan(ctx, q)
		return out, true, err
	case "file-library.mutate":
		m, err := rpcParams[protocol.LibraryMutation](r.Params)
		if err != nil {
			return nil, true, err
		}
		out, err := (filebrowser.WriteService{Repository: t.Store}).Mutate(ctx, m)
		return out, true, err
	case "file-library.content":
		q, err := rpcParams[struct {
			ID string `json:"id"`
		}](r.Params)
		if err != nil {
			return nil, true, err
		}
		entry, err := (filebrowser.Service{Repository: t.Store}).Entry(ctx, q.ID)
		if err != nil {
			return nil, true, err
		}
		original, err := t.Store.Resource(ctx, q.ID)
		return protocol.LibraryContent{Entry: entry, Original: original}, true, err
	case "file-library.entry":
		q, err := rpcParams[struct {
			ID string `json:"id"`
		}](r.Params)
		if err != nil {
			return nil, true, err
		}
		out, err := (filebrowser.Service{Repository: t.Store}).Entry(ctx, q.ID)
		return out, true, err
	case "file-library.page":
		q, err := rpcParams[protocol.LibraryQuery](r.Params)
		if err != nil {
			return nil, true, err
		}
		out, err := (filebrowser.Service{Repository: t.Store}).Page(ctx, q)
		return out, true, err
	case "file-library.folders":
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, true, err
		}
		out, err := t.Store.FileBrowserFolders(ctx)
		return map[string]any{"items": out}, true, err
	default:
		return nil, false, nil
	}
}
