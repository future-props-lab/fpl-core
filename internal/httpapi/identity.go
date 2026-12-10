package httpapi

import (
	"context"
	"crypto/subtle"
	"net/http"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/peer"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type Revoke func(context.Context, string, string) error
type Identity struct {
	Store             *identity.Store
	Keys              *identity.Keys
	Invitations       *identity.Invitations
	Setup             *identity.Setup
	Origin            string
	CancelAccount     Revoke
	Peers             *peer.Issuer
	PrepareAccount    func(context.Context, identity.Account) error
	BootstrapUnused   func(context.Context, identity.Account) error
	BootstrapPrepare  func(context.Context, identity.Account) error
	AllowLocalSession bool
	LocalDesktop      *LocalDesktop
}
type endpoint func(http.ResponseWriter, *http.Request) error

func handle(next endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := next(w, r); err != nil {
			fault.Write(w, err)
		}
	}
}

// Boundary validates exact loopback origin without trusting forwarded headers.
func Boundary(origin string, next http.Handler) http.Handler {
	guarded, err := httpguard.Boundary(origin, next)
	if err != nil {
		panic(err)
	}
	return guarded
}
func (i Identity) Current(r *http.Request, admin bool) (identity.Session, error) {
	cookie, err := r.Cookie("core_session")
	if err != nil {
		return identity.Session{}, fault.New(401, "unauthorized", "请先登录")
	}
	s, err := i.Store.Session(r.Context(), cookie.Value, "core")
	if err != nil {
		return s, err
	}
	if admin && s.Role != "admin" {
		return s, fault.New(403, "forbidden", "需要管理员权限")
	}
	if s.MustChangePassword {
		allowed := (r.Method == "GET" && (r.URL.Path == "/v1/identity/me" || r.URL.Path == "/v1/session")) || (r.Method == "POST" && (r.URL.Path == "/v1/identity/me/password" || r.URL.Path == "/v1/identity/logout"))
		if !allowed {
			return s, fault.New(403, "password_change_required", "请先修改密码")
		}
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		if r.Header.Get("Origin") != i.Origin || subtle.ConstantTimeCompare([]byte(s.CSRF), []byte(r.Header.Get("X-Core-CSRF"))) != 1 {
			return s, fault.New(403, "forbidden", "请求验证失效，请刷新")
		}
	}
	return s, nil
}
func (i Identity) browser(r *http.Request) error {
	if r.Header.Get("Origin") != i.Origin {
		return fault.New(403, "invalid_origin", "请求来源无效")
	}
	return nil
}
func cookies(w http.ResponseWriter, c identity.Credentials) {
	http.SetCookie(w, &http.Cookie{Name: "core_session", Value: c.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 86400})
	http.SetCookie(w, &http.Cookie{Name: "core_csrf", Value: c.CSRF, Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: 86400})
}
func permissions(role string) []string { return protocol.PermissionKeys(role) }
func (i Identity) Install(mux *http.ServeMux) {
	i.installLocalDesktop(mux)
	i.installFirstAdmin(mux)
	i.installSetup(mux)
	i.installKeys(mux)
	i.installInvitations(mux)
	mux.HandleFunc("POST /v1/session/local", handle(func(w http.ResponseWriter, r *http.Request) error {
		if !i.AllowLocalSession {
			return fault.New(403, "explicit_login_required", "请使用账号密码或私有首账号引导登录")
		}
		if err := i.browser(r); err != nil {
			return err
		}
		a, err := i.Store.LocalOwner(r.Context())
		if err != nil {
			return err
		}
		if cookie, err := r.Cookie("core_session"); err == nil {
			if prior, err := i.Store.Session(r.Context(), cookie.Value, "core"); err == nil {
				if _, err := i.Current(r, false); err != nil {
					return err
				}
				a, err = i.Store.Account(r.Context(), prior.AccountID)
				if err != nil {
					return err
				}
			}
		}
		c, err := i.Store.Issue(r.Context(), a.ID, "core", 24*time.Hour)
		if err != nil {
			return err
		}
		cookies(w, c)
		jsonio.Write(w, 200, map[string]any{"csrf": c.CSRF, "owner": a})
		return nil
	}))
	mux.HandleFunc("GET /v1/session", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, false)
		if err != nil {
			return err
		}
		a, err := i.Store.Account(r.Context(), s.AccountID)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"owner": a})
		return nil
	}))
	login := handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := i.browser(r); err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}](w, r, 16<<10)
		if err != nil {
			return err
		}
		c, err := i.Store.LoginFrom(r.Context(), body.Username, body.Password, "local", requestIP(r))
		if err != nil {
			return err
		}
		cookies(w, c)
		jsonio.Write(w, 200, map[string]any{"csrf": c.CSRF, "owner": c.Account})
		return nil
	})
	mux.HandleFunc("POST /v1/identity/login", login)
	mux.HandleFunc("POST /v1/auth/login", login)
	mux.HandleFunc("POST /v1/identity/logout", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, false)
		if err != nil {
			return err
		}
		if err := i.Store.RevokeAll(r.Context(), s.AccountID); err != nil {
			return err
		}
		for _, name := range []string{"core_session", "core_csrf"} {
			http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: name == "core_session", SameSite: http.SameSiteStrictMode})
		}
		jsonio.Write(w, 200, map[string]bool{"logged_out": true})
		return nil
	}))
	mux.HandleFunc("GET /v1/identity/me", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, false)
		if err != nil {
			return err
		}
		a, err := i.Store.Account(r.Context(), s.AccountID)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"account": a, "permissions": permissions(a.Role)})
		return nil
	}))
	mux.HandleFunc("GET /v1/identity/accounts", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := i.Current(r, true); err != nil {
			return err
		}
		items, err := i.Store.Accounts(r.Context())
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	type create struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Role        string `json:"role,omitempty"`
	}
	mux.HandleFunc("POST /v1/identity/accounts", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := i.Current(r, true); err != nil {
			return err
		}
		b, err := jsonio.Decode[create](w, r, 16<<10)
		if err != nil {
			return err
		}
		if b.Role == "" {
			b.Role = "user"
		}
		a, err := i.Store.CreatePrepared(r.Context(), b.Username, b.DisplayName, b.Password, b.Role, "", i.PrepareAccount)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, a)
		return nil
	}))
	mux.HandleFunc("PATCH /v1/identity/accounts/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := i.Current(r, true); err != nil {
			return err
		}
		b, err := jsonio.Decode[struct {
			Active   *bool  `json:"active"`
			Expected *int64 `json:"expected_revision"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		if b.Active == nil || b.Expected == nil || *b.Expected < 0 {
			return fault.New(422, "validation", "账号字段无效")
		}
		id := r.PathValue("id")
		if err := i.Store.Update(r.Context(), id, *b.Active, *b.Expected); err != nil {
			return err
		}
		if !*b.Active && i.CancelAccount != nil {
			if err := i.CancelAccount(r.Context(), id, ""); err != nil {
				return err
			}
		}
		jsonio.Write(w, 200, map[string]bool{"updated": true})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/accounts/{id}/password", handle(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := i.Current(r, true); err != nil {
			return err
		}
		b, err := jsonio.Decode[struct {
			Password string `json:"password"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		if err := i.Store.ResetPassword(r.Context(), r.PathValue("id"), b.Password); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"updated": true, "sessions_revoked": true})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/me/password", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := i.Current(r, false)
		if err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Current  string `json:"current_password"`
			Password string `json:"password"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		if err := i.Store.ChangePassword(r.Context(), s.AccountID, body.Current, body.Password); err != nil {
			return err
		}
		http.SetCookie(w, &http.Cookie{Name: "core_session", Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: "core_csrf", Value: "", Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: -1})
		jsonio.Write(w, 200, map[string]bool{"updated": true, "sessions_revoked": true})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/invitations", handle(func(w http.ResponseWriter, r *http.Request) error {
		session, err := i.Current(r, true)
		if err != nil {
			return err
		}
		if i.Invitations == nil {
			return fault.New(503, "credentials_unavailable", "邀请码组件不可用")
		}
		_, secret, err := i.Invitations.Create(r.Context(), session, "单次邀请", 1, 1, requestIP(r))
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, map[string]any{"invitation": secret, "expires_in": 86400})
		return nil
	}))
	mux.HandleFunc("POST /v1/identity/register", handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := i.browser(r); err != nil {
			return err
		}
		b, err := jsonio.Decode[struct {
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
			Password    string `json:"password"`
			Invitation  string `json:"invitation"`
		}](w, r, 16<<10)
		if err != nil {
			return err
		}
		if len(b.Invitation) < 32 || len(b.Invitation) > 256 {
			return fault.New(403, "forbidden", "需要有效邀请")
		}
		credentials, err := i.Store.RedeemInvitation(r.Context(), identity.AccountRegistration{Username: b.Username, DisplayName: b.DisplayName, Password: b.Password, Invitation: b.Invitation}, requestIP(r), i.PrepareAccount)
		if err != nil {
			return err
		}
		cookies(w, credentials)
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, credentials.Account)
		return nil
	}))
	i.installApplications(mux)
	i.installClients(mux)
	if i.Peers != nil {
		i.installPeers(mux)
	}
}
