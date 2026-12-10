package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

type fileBrowserAuthority interface {
	FileLibraryPage(context.Context, string, protocol.LibraryQuery) (protocol.LibraryPage, error)
	FileLibraryFolders(context.Context, string) ([]protocol.LibraryFolder, error)
}

func (h *Host) installFileBrowser(mux *http.ServeMux) {
	h.installFileBrowserContent(mux)
	h.installFileBrowserExport(mux)
	h.installFileBrowserWrites(mux)
	h.installFileBrowserUploads(mux)
	h.installFileBrowserImports(mux)
	mux.HandleFunc("GET /v1/core/file-library", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		q, err := protocol.ParseLibraryQuery(r.URL.Query())
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(fileBrowserAuthority)
		if !ok {
			return fault.New(503, "core_file_library_unavailable", "Core 文件目录接口未连接")
		}
		out, err := core.FileLibraryPage(r.Context(), p.Token, q)
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET /v1/core/file-library/folders", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(fileBrowserAuthority)
		if !ok {
			return fault.New(503, "core_file_library_unavailable", "Core 文件目录接口未连接")
		}
		items, err := core.FileLibraryFolders(r.Context(), p.Token)
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
}

// ProjectFileBrowser installs only the common HTTP contract. Each application
// supplies its own owner-scoped facts and authoritative reference extractor.
type ProjectFileBrowser struct {
	Projects   func(context.Context, string) ([]protocol.FileProjectSummary, error)
	References func(context.Context, string, string) ([]string, error)
}

func (f ProjectFileBrowser) Install(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/app/file-projects", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := Current(r.Context())
		if err != nil {
			return err
		}
		if f.Projects == nil {
			return fault.New(503, "file_projects_unavailable", "应用项目目录未连接")
		}
		items, err := f.Projects(r.Context(), p.OwnerID)
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	if f.References != nil {
		mux.HandleFunc("GET /v1/app/file-projects/{project}/references", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := Current(r.Context())
			if err != nil {
				return err
			}
			ids, err := f.References(r.Context(), p.OwnerID, r.PathValue("project"))
			if err != nil {
				return err
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, map[string]any{"asset_ids": ids})
			return nil
		}))
	}
}
