package apphost

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type applicationPasswordAuthority interface {
	ReauthenticateApplication(context.Context, string, string) error
}

func (h *Host) installApplicationPassword(mux *http.ServeMux) {
	for _, path := range []string{"/v1/auth/reauth", "/v1/core/auth/reauth"} {
		mux.HandleFunc("POST "+path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			if p.plugin != nil || p.peer != nil {
				return fault.New(403, "browser_session_required", "需要原应用浏览器会话")
			}
			body, err := jsonio.Decode[struct {
				Password string `json:"password"`
			}](w, r, 16<<10)
			if err != nil {
				return err
			}
			core, ok := h.cfg.Core.(applicationPasswordAuthority)
			if !ok {
				return fault.New(503, "core_identity_unavailable", "Core 浏览器验证接口未连接")
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			if err = core.ReauthenticateApplication(r.Context(), p.Token, body.Password); err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			w.WriteHeader(http.StatusNoContent)
			return nil
		}))
	}
}
