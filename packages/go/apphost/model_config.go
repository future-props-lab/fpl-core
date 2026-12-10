package apphost

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type modelConfigAuthority interface {
	ExportModelConfig(context.Context, string) (modelconfig.Document, error)
	ImportModelConfig(context.Context, string, modelconfig.ImportRequest) (client.ModelConfigImportResult, error)
}

func (h *Host) installModelConfig(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/core/model-config/export", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(modelConfigAuthority)
		if !ok {
			return fault.New(503, "model_config_unavailable", "模型配置交换入口未连接")
		}
		d, err := core.ExportModelConfig(r.Context(), p.Token)
		if err != nil {
			return err
		}
		raw, err := modelconfig.Encode(d)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="fpl-model-config.json"`)
		w.Header().Set("Cache-Control", "no-store")
		_, err = w.Write(raw)
		return err
	}))
	mux.HandleFunc("POST /v1/core/model-config/imports", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(modelConfigAuthority)
		if !ok {
			return fault.New(503, "model_config_unavailable", "模型配置交换入口未连接")
		}
		in, err := jsonio.Decode[modelconfig.ImportRequest](w, r, modelconfig.MaximumBytes+64<<10)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		out, err := core.ImportModelConfig(r.Context(), p.Token, in)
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
