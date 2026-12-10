package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"io"
	"net/http"
	"os"
	"time"
)

type fileExportAuthority interface {
	FileLibraryExportPlan(context.Context, string, protocol.LibraryExportQuery) (protocol.LibraryExportPlan, error)
	CopyResource(context.Context, string, protocol.Resource, int64, io.Writer) error
}

func (h *Host) installFileBrowserExport(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/core/file-library/folder-export", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(fileExportAuthority)
		if !ok {
			return fault.New(503, "core_file_export_unavailable", "Core 文件归档接口未连接")
		}
		q := protocol.LibraryExportQuery{FolderID: r.URL.Query().Get("folder_id")}
		plan, err := core.FileLibraryExportPlan(r.Context(), p.Token, q)
		if err != nil {
			return err
		}
		file, err := filebrowser.BuildArchive(r.Context(), plan, func(ctx context.Context, source protocol.Resource, out io.Writer) error {
			return core.CopyResource(ctx, p.Token, source, 256<<20, out)
		})
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()
		current, err := core.FileLibraryExportPlan(r.Context(), p.Token, q)
		if err != nil {
			return err
		}
		if current.Fingerprint != plan.Fingerprint {
			return fault.New(409, "revision_conflict", "归档目录已更新，请重新导出")
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		filebrowserhttp.PrepareArchive(w)
		http.ServeContent(w, r, "files.zip", time.Time{}, file)
		return nil
	}))
}
