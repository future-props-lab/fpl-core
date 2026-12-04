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
	FileLibraryContent(context.Context, string, string) (protocol.LibraryContent, error)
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
		source, err := core.FileLibraryContent(r.Context(), p.Token, r.PathValue("id"))
		if err != nil {
			return err
		}
		entry := source.Entry
		if entry.ID != source.Original.ID || entry.SHA256 != source.Original.SHA256 || entry.ByteSize != source.Original.ByteSize || entry.MIMEType != source.Original.MIMEType || entry.ApplicationID != source.Original.ApplicationID {
			return fault.New(503, "resource_receipt_mismatch", "文件展示信息与原件回执不匹配")
		}
		// Keep large video downloads out of Go heap; no unverified partial body is sent.
		file, err := os.CreateTemp("", "fpl-library-content-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if err := core.CopyResource(r.Context(), p.Token, source.Original, 256<<20, file); err != nil {
			return err
		}
		current, err := core.FileLibraryContent(r.Context(), p.Token, entry.ID)
		if err != nil {
			return err
		}
		if current.Original != source.Original || current.Entry.Resource != entry.Resource || current.Entry.Revision != entry.Revision {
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
