package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type coreBrowserRPC struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Only explicitly bound operations cross this boundary. Never forward a
// browser-supplied RPC envelope or accept a caller-specified application.
func (h *Host) installCoreRPC(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/core/rpc", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[coreBrowserRPC](w, r, 2<<20)
		if err != nil {
			return err
		}
		switch input.Method {
		case "model.generation-options":
			return h.generationOptions(w, r, p, input.Params)
		case "resource.upload.begin", "resource.upload.append", "resource.upload.status", "resource.upload.finish", "resource.upload.abort":
			return h.fileUploadRPC(w, r, p, input)
		default:
			return fault.New(403, "forbidden", "此浏览器接口不允许该操作")
		}
	}))
}

type generationOptionsAuthority interface {
	GenerationOptions(context.Context, string) (protocol.GenerationOptions, error)
}

func (h *Host) generationOptions(w http.ResponseWriter, r *http.Request, p Principal, params json.RawMessage) error {
	if !slices.Contains(protocol.PermissionKeys(p.Account.Role), "models.use") {
		return fault.New(403, "insufficient_permission", "需要模型使用权限")
	}
	// A missing value or JSON null is not an empty object.
	var empty map[string]json.RawMessage
	if json.Unmarshal(params, &empty) != nil || empty == nil || len(empty) != 0 {
		return fault.New(422, "invalid_request", "模型参数声明查询只接受空参数对象")
	}
	ctx := r.Context()
	if err := p.refreshBrowserSession(ctx); err != nil {
		return err
	}
	core, ok := h.cfg.Core.(generationOptionsAuthority)
	if !ok {
		return fault.New(503, "core_generation_options_unavailable", "Core 模型参数声明接口未连接")
	}
	result, err := core.GenerationOptions(ctx, p.Token)
	if err != nil {
		return err
	}
	if err = p.refreshBrowserSession(ctx); err != nil {
		return err
	}
	jsonio.Write(w, http.StatusOK, result)
	return nil
}
