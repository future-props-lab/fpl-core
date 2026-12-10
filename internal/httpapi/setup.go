package httpapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (i Identity) installSetup(mux *http.ServeMux) {
	if i.Setup == nil {
		return
	}
	host := func(r *http.Request) error {
		if err := i.browser(r); err != nil {
			return err
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			return fault.New(403, "setup_host_required", "领取安装授权需要独立Host证明")
		}
		return nil
	}
	mux.HandleFunc("POST /v1/setup/authorizations", handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := host(r); err != nil {
			return err
		}
		q, err := jsonio.Decode[protocol.SetupRequest](w, r, 16384)
		if err != nil {
			return err
		}
		out, err := i.Setup.Begin(r.Context(), q)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET /v1/setup/authorizations/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
		session, err := i.Current(r, false)
		if err != nil {
			return err
		}
		out, err := i.Setup.Summary(r.Context(), session, r.PathValue("id"))
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("POST /v1/setup/authorizations/{id}/approve", handle(func(w http.ResponseWriter, r *http.Request) error {
		session, err := i.Current(r, false)
		if err != nil {
			return err
		}
		out, err := i.Setup.Approve(r.Context(), session, r.PathValue("id"))
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("POST /v1/setup/authorizations/{id}/exchange", handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := host(r); err != nil {
			return err
		}
		q, err := jsonio.Decode[struct {
			Verifier string `json:"verifier"`
		}](w, r, 1024)
		if err != nil {
			return err
		}
		out, err := i.Setup.Exchange(r.Context(), r.PathValue("id"), q.Verifier)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/installation", handle(func(w http.ResponseWriter, r *http.Request) error {
		q, err := jsonio.Decode[protocol.InstallationProof](w, r, 4096)
		if err != nil {
			return err
		}
		if r.Header.Get("Cookie") != "" {
			return fault.New(403, "setup_host_required", "安装配对验证不接受浏览器Cookie")
		}
		if err = i.applicationCredential(r, q.ApplicationID); err != nil {
			return err
		}
		out, err := i.Store.VerifyInstallation(r.Context(), q)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
}
