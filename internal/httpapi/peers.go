package httpapi

import (
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/peer"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (i Identity) applicationCredential(r *http.Request, application string) error {
	if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
		return fault.New(403, "forbidden", "需要应用服务请求")
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return fault.New(401, "unauthorized", "应用配对无效")
	}
	_, err := i.Store.Client(r.Context(), application, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return err
}
func (i Identity) installPeers(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/identity/peer-grant", handle(func(w http.ResponseWriter, r *http.Request) error {
		body, err := jsonio.Decode[peer.Request](w, r, 2<<20)
		if err != nil {
			return err
		}
		if err := i.applicationCredential(r, body.ApplicationID); err != nil {
			return err
		}
		result, err := i.Peers.Issue(r.Context(), body)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/peer-verify", handle(func(w http.ResponseWriter, r *http.Request) error {
		body, err := jsonio.Decode[struct {
			ApplicationID string `json:"application_id"`
			Grant         string `json:"grant"`
		}](w, r, 2<<20)
		if err != nil {
			return err
		}
		if err := i.applicationCredential(r, body.ApplicationID); err != nil {
			return err
		}
		grant, account, err := i.Peers.Verify(r.Context(), body.ApplicationID, body.Grant)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, struct {
			peer.Grant
			Account any `json:"account"`
		}{Grant: grant, Account: account})
		return nil
	}))
}
