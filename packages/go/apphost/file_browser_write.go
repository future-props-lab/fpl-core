package apphost

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

type fileWriteAuthority interface {
	MutateFileLibrary(context.Context, string, protocol.LibraryMutation) (json.RawMessage, error)
}

func (h *Host) installFileBrowserWrites(mux *http.ServeMux) {
	for _, route := range filebrowserhttp.WriteRoutes("/v1/core/file-library") {
		mux.HandleFunc(route.Pattern, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			core, ok := h.cfg.Core.(fileWriteAuthority)
			if !ok {
				return fault.New(503, "core_file_writes_unavailable", "Core 文件变更接口未连接")
			}
			change, err := filebrowserhttp.DecodeMutation(w, r, route)
			if err != nil {
				return err
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			out, err := core.MutateFileLibrary(r.Context(), p.Token, change)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
