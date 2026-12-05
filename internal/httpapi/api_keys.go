package httpapi

import (
	"encoding/json"
	"net"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func requestIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	return host
}

func (i Identity) installKeys(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/auth/reauth", handle(func(w http.ResponseWriter, r *http.Request) error {
		session, err := i.Current(r, false)
		if err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Password string `json:"password"`
		}](w, r, 16<<10)
		if err != nil {
			return err
		}
		if err := i.Store.ReauthenticateFrom(r.Context(), session, body.Password, requestIP(r)); err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))
	// These routes deliberately accept browser sessions only. A management key
	// cannot mint, renew or reveal itself, even when it has studio:write.
	for _, route := range []struct{ method, suffix, action string }{
		{"GET", "", "list"}, {"POST", "", "create"},
		{"POST", "/{key_id}/secret", "secret"},
		{"POST", "/{key_id}/revoke", "revoke"},
		{"POST", "/{key_id}/renew", "renew"},
		{"DELETE", "/{key_id}", "delete"},
	} {
		mux.HandleFunc(route.method+" /v1/account/api-keys"+route.suffix, handle(func(w http.ResponseWriter, r *http.Request) error {
			session, err := i.Current(r, false)
			if err != nil {
				return err
			}
			if i.Keys == nil {
				return fault.New(503, "credentials_unavailable", "管理密钥组件不可用")
			}
			w.Header().Set("Cache-Control", "no-store")
			switch route.action {
			case "list":
				keys, err := i.Keys.List(r.Context(), session)
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, keys)
			case "create":
				body, err := jsonio.Decode[struct {
					Name   string          `json:"name"`
					Scopes []string        `json:"scopes"`
					Days   json.RawMessage `json:"expires_in_days"`
				}](w, r, 16<<10)
				if err != nil {
					return err
				}
				days, err := apiKeyDays(body.Days)
				if err != nil {
					return err
				}
				key, secret, err := i.Keys.Create(r.Context(), session, body.Name, body.Scopes, days, requestIP(r))
				if err != nil {
					return err
				}
				jsonio.Write(w, 201, map[string]any{"api_key": key, "secret": secret})
			case "secret":
				secret, err := i.Keys.Reveal(r.Context(), session, r.PathValue("key_id"), requestIP(r))
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, map[string]string{"secret": secret})
			default:
				body, err := jsonio.Decode[struct {
					Expected *int64          `json:"expected_revision"`
					Days     json.RawMessage `json:"expires_in_days,omitempty"`
				}](w, r, 16<<10)
				if err != nil {
					return err
				}
				if body.Expected == nil || (route.action != "renew" && body.Days != nil) {
					return fault.New(422, "validation", "需要修订版本及对应操作字段")
				}
				days, err := apiKeyDays(body.Days)
				if err != nil {
					return err
				}
				key, err := i.Keys.Change(r.Context(), session, r.PathValue("key_id"), route.action, *body.Expected, days, requestIP(r))
				if err != nil {
					return err
				}
				if route.action == "delete" {
					w.WriteHeader(204)
				} else {
					jsonio.Write(w, 200, key)
				}
			}
			return nil
		}))
	}
}

func apiKeyDays(raw json.RawMessage) (int, error) {
	days, err := integerField(raw, 90, 1, 365)
	return int(days), err
}
