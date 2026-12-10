package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"io"
	"net/http"
)

type fileImportAuthority interface {
	ImportFileLibrary(context.Context, string, string, string, io.Reader) (protocol.LibraryImportResult, error)
	FileLibraryImportStatus(context.Context, string, string) (protocol.LibraryImportStatus, error)
}

func (h *Host) installFileBrowserImports(mux *http.ServeMux) {
	for _, kind := range []string{"directory", "archive"} {
		mux.HandleFunc("POST /v1/core/file-library/"+kind+"-imports", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			core, ok := h.cfg.Core.(fileImportAuthority)
			if !ok {
				return fault.New(503, "core_file_import_unavailable", "Core 文件导入端口未连接")
			}
			r.Body = http.MaxBytesReader(w, r.Body, filebrowserhttp.ImportBodyLimit)
			out, err := core.ImportFileLibrary(r.Context(), p.Token, kind, r.Header.Get("Content-Type"), r.Body)
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
	mux.HandleFunc("GET /v1/core/file-library/imports/{request_id}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(fileImportAuthority)
		if !ok {
			return fault.New(503, "core_file_import_unavailable", "Core 文件导入端口未连接")
		}
		out, err := core.FileLibraryImportStatus(r.Context(), p.Token, r.PathValue("request_id"))
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
