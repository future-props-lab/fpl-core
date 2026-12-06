package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type LocalDesktop struct {
	Applications     map[string]identity.LocalDesktopApplication
	CheckRuntime     func(context.Context) error
	AdmitApplication func(context.Context, string) error
}

func (i Identity) installLocalDesktop(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/identity/desktop-session", handle(func(w http.ResponseWriter, r *http.Request) error {
		if i.LocalDesktop == nil || i.LocalDesktop.CheckRuntime == nil {
			return fault.New(404, "desktop_entry_unavailable", "此实例未配置本地进入")
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			return fault.New(403, "desktop_service_required", "本机进入只接受应用服务启动证明")
		}
		if err := i.LocalDesktop.CheckRuntime(r.Context()); err != nil {
			return err
		}
		q, err := jsonio.Decode[struct {
			Application string `json:"application_id"`
			Bridge      string `json:"bridge_token"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		if err = i.applicationCredential(r, q.Application); err != nil {
			return err
		}
		if i.LocalDesktop.AdmitApplication != nil {
			if err = i.LocalDesktop.AdmitApplication(r.Context(), q.Application); err != nil {
				return err
			}
		}
		bound, ok := i.LocalDesktop.Applications[q.Application]
		if !ok {
			return fault.New(403, "desktop_entry_unavailable", "此应用未配置本机原身份")
		}
		value, err := i.Store.LocalDesktopSession(r.Context(), bound, q.Application, r.Header.Get("Authorization")[len("Bearer "):], q.Bridge)
		if err != nil {
			return err
		}
		if err = i.LocalDesktop.CheckRuntime(r.Context()); err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			return errors.Join(err, i.Store.Revoke(cleanup, value.Token))
		}
		jsonio.Write(w, 200, value)
		return nil
	}))
}
