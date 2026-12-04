package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"io"
	"net/http"
	"os"
	"time"
)

type fileContentAuthority interface {
	FileLibraryEntry(context.Context, string, string) (protocol.LibraryEntry, error)
	CopyResource(context.Context, string, protocol.Resource, int64, io.Writer) error
}

func (h *Host) installFileBrowserContent(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/core/file-library/entries/{id}/content", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(fileContentAuthority)
		if !ok {
			return fault.New(503, "core_file_content_unavailable", "Core 文件内容接口未连接")
		}
		entry, err := core.FileLibraryEntry(r.Context(), p.Token, r.PathValue("id"))
		if err != nil {
			return err
		}
		// Keep large video downloads out of Go heap; no unverified partial body is sent.
		file, err := os.CreateTemp("", "fpl-library-content-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if err := core.CopyResource(r.Context(), p.Token, entry.Resource, 256<<20, file); err != nil {
			return err
		}
		current, err := core.FileLibraryEntry(r.Context(), p.Token, entry.ID)
		if err != nil {
			return err
		}
		if current.Resource != entry.Resource || current.Revision != entry.Revision {
			return fault.New(409, "revision_conflict", "文件已被其他操作更新，请重新读取")
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		filebrowserhttp.PrepareContent(w, entry, r.URL.Query().Get("download") == "true")
		http.ServeContent(w, r, entry.Name, time.Time{}, file)
		return nil
	}))
}
