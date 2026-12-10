package httpapi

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

func (b Business) installFileBrowserExport(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/file-library/folder-export", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		q := protocol.LibraryExportQuery{FolderID: r.URL.Query().Get("folder_id")}
		service := filebrowser.ExportService{Repository: t.Store}
		plan, err := service.Plan(r.Context(), q)
		if err != nil {
			return err
		}
		file, err := filebrowser.BuildArchive(r.Context(), plan, func(ctx context.Context, source protocol.Resource, out io.Writer) error {
			content, current, err := t.Resources.Content(ctx, source.ID)
			if err != nil {
				return err
			}
			defer content.Close()
			if current != source {
				return fault.New(409, "revision_conflict", "归档原件已更新")
			}
			_, err = io.Copy(out, content)
			return err
		})
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if _, err = b.tenant(r); err != nil {
			return err
		}
		current, err := service.Plan(r.Context(), q)
		if err != nil {
			return err
		}
		if current.Fingerprint != plan.Fingerprint {
			return fault.New(409, "revision_conflict", "归档目录已更新，请重新导出")
		}
		filebrowserhttp.PrepareArchive(w)
		http.ServeContent(w, r, "files.zip", time.Time{}, file)
		return nil
	}))
}
