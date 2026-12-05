package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (i Identity) installApplications(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/identity/applications", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, true)
		if err != nil {
			return err
		}
		b, err := jsonio.Decode[identity.Application](w, r, 4096)
		if err != nil {
			return err
		}
		app, err := i.Store.Register(r.Context(), b, "")
		if err != nil {
			return err
		}
		if err := i.Store.Grant(r.Context(), s.AccountID, b.ID); err != nil {
			return err
		}
		app.AccountID = s.AccountID
		jsonio.Write(w, 200, app)
		return nil
	}))
	mux.HandleFunc("GET /v1/identity/authorizations", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, false)
		if err != nil {
			return err
		}
		items, err := i.Store.Applications(r.Context(), s.AccountID)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	mux.HandleFunc("DELETE /v1/identity/authorizations/{application}", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, false)
		if err != nil {
			return err
		}
		app := r.PathValue("application")
		if err := i.Store.RevokeApplication(r.Context(), s.AccountID, app); err != nil {
			return err
		}
		if i.CancelAccount != nil {
			if err := i.CancelAccount(r.Context(), s.AccountID, app); err != nil {
				return err
			}
		}
		jsonio.Write(w, 200, map[string]bool{"revoked": true})
		return nil
	}))
	mux.HandleFunc("DELETE /v1/identity/applications/{application}", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := i.Current(r, true); err != nil {
			return err
		}
		app := r.PathValue("application")
		if err := i.Store.RemoveApplication(r.Context(), app); err != nil {
			return err
		}
		if i.CancelAccount != nil {
			accounts, err := i.Store.Accounts(r.Context())
			if err != nil {
				return err
			}
			for _, a := range accounts {
				if err := i.CancelAccount(r.Context(), a.ID, app); err != nil {
					return err
				}
			}
		}
		jsonio.Write(w, 200, map[string]bool{"revoked": true})
		return nil
	}))
	mux.HandleFunc("GET /v1/identity/authorize", handle(func(w http.ResponseWriter, r *http.Request) error {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(r.URL.RawQuery) > 1024 || len(query) != 2 || len(query["application_id"]) != 1 || len(query["state"]) != 1 {
			return fault.New(422, "validation", "应用登录参数无效")
		}
		state := query.Get("state")
		if len(state) < 16 || len(state) > 128 {
			return fault.New(422, "validation", "登录状态无效")
		}
		application := query.Get("application_id")
		if _, err := i.Store.Application(r.Context(), application); err != nil {
			return err
		}
		s, err := i.Current(r, false)
		if err != nil {
			var public *fault.Error
			if errors.As(err, &public) && public.Status == 401 {
				// The destination is reconstructed from exactly two validated
				// authorize fields. No URL, host or login return is caller supplied.
				back := "/v1/identity/authorize?" + url.Values{"application_id": {application}, "state": {state}}.Encode()
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, "/auth/login?"+url.Values{"return_to": {back}}.Encode(), http.StatusSeeOther)
				return nil
			}
			return err
		}
		code, app, err := i.Store.Code(r.Context(), s.AccountID, application)
		if err != nil {
			return err
		}
		q := url.Values{"code": {code}, "state": {state}}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, app.Origin+app.Callback+"#"+q.Encode(), http.StatusSeeOther)
		return nil
	}))
}

type clientBody struct {
	ApplicationID string   `json:"application_id"`
	Code          string   `json:"code,omitempty"`
	Session       string   `json:"session,omitempty"`
	OwnerID       string   `json:"owner_user_id,omitempty"`
	IDs           []string `json:"ids,omitempty"`
	Usernames     []string `json:"usernames,omitempty"`
	Permission    string   `json:"permission,omitempty"`
}

func (i Identity) client(w http.ResponseWriter, r *http.Request) (clientBody, string, error) {
	if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
		return clientBody{}, "", fault.New(403, "forbidden", "需要应用服务请求")
	}
	b, err := jsonio.Decode[clientBody](w, r, 512<<10)
	if err != nil {
		return b, "", err
	}
	credential := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if _, err := i.Store.Client(r.Context(), b.ApplicationID, credential); err != nil {
		return b, "", err
	}
	return b, credential, nil
}
func (i Identity) installClients(mux *http.ServeMux) {
	i.installApplicationPassword(mux)
	mux.HandleFunc("POST /v1/identity/plugin-session", handle(func(w http.ResponseWriter, r *http.Request) error {
		b, _, err := i.client(w, r)
		if err != nil {
			return err
		}
		value, err := i.Store.DelegateApplication(r.Context(), b.ApplicationID, b.Session)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, value)
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/exchange", handle(func(w http.ResponseWriter, r *http.Request) error {
		b, c, err := i.client(w, r)
		if err != nil {
			return err
		}
		value, err := i.Store.Exchange(r.Context(), b.ApplicationID, c, b.Code)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, value)
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/introspect", handle(func(w http.ResponseWriter, r *http.Request) error {
		b, _, err := i.client(w, r)
		if err != nil {
			return err
		}
		s, err := i.Store.Session(r.Context(), b.Session, b.ApplicationID)
		if err != nil {
			return err
		}
		a, err := i.Store.Account(r.Context(), s.AccountID)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"account": a, "session_id": identity.SessionID(b.Session), "expires": s.Expires, "kind": s.Kind, "audience": s.Audience})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/task-account", handle(func(w http.ResponseWriter, r *http.Request) error {
		b, _, err := i.client(w, r)
		if err != nil {
			return err
		}
		allowed, err := i.Store.HasGrant(r.Context(), b.OwnerID, b.ApplicationID)
		if err != nil {
			return err
		}
		if !allowed {
			return fault.New(403, "forbidden", "账号尚未授权此应用")
		}
		a, err := i.Store.Account(r.Context(), b.OwnerID)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"account": a, "allowed": slices.Contains(permissions(a.Role), b.Permission)})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/revoke", handle(func(w http.ResponseWriter, r *http.Request) error {
		b, _, err := i.client(w, r)
		if err != nil {
			return err
		}
		if _, err := i.Store.Session(r.Context(), b.Session, b.ApplicationID); err != nil {
			return err
		}
		if err := i.Store.Revoke(r.Context(), b.Session); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"revoked": true})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/directory", handle(func(w http.ResponseWriter, r *http.Request) error {
		b, _, err := i.client(w, r)
		if err != nil {
			return err
		}
		if len(b.IDs) > 2000 || len(b.Usernames) > 2000 {
			return fault.New(422, "validation", "账号查询范围无效")
		}
		ownerID := b.OwnerID
		if b.Session != "" {
			s, err := i.Store.Session(r.Context(), b.Session, b.ApplicationID)
			if err != nil {
				return err
			}
			ownerID = s.AccountID
		} else {
			granted, err := i.Store.HasGrant(r.Context(), ownerID, b.ApplicationID)
			if err != nil {
				return err
			}
			if !granted {
				return fault.New(403, "forbidden", "账号尚未授权此应用")
			}
		}
		a, err := i.Store.Account(r.Context(), ownerID)
		if err != nil {
			return err
		}
		all, err := i.Store.Accounts(r.Context())
		if err != nil {
			return err
		}
		public := func(a identity.Account) map[string]any {
			return map[string]any{"id": a.ID, "username": a.Username, "display_name": a.DisplayName, "active": a.Active}
		}
		caller := public(a)
		caller["platform_role"] = a.Role
		caller["revision"] = a.Revision
		items := []map[string]any{}
		for _, profile := range all {
			if slices.Contains(b.IDs, profile.ID) || slices.Contains(b.Usernames, profile.Username) {
				items = append(items, public(profile))
			}
		}
		jsonio.Write(w, 200, map[string]any{"caller": caller, "profiles": items})
		return nil
	}))
}
