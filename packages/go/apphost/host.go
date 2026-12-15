// Package apphost supplies Core-backed identity for independently maintained Go applications.
// It owns no workshop business state and never reads the Core database.
package apphost

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type Authority interface {
	ApplicationID() string
	Exchange(context.Context, string) (client.Credentials, error)
	Introspect(context.Context, string) (client.Session, error)
	Revoke(context.Context, string) error
}
type Config struct {
	Origin        string
	CoreOrigin    string
	Core          Authority
	SessionSecret []byte
	// OwnerAliases is explicit migration metadata; no implicit owner merging is allowed.
	OwnerAliases map[string]string
	// PeerRoutes is a separate, explicitly registered provider surface. Normal
	// browser routes are never exposed by a peer grant.
	PeerRoutes *PeerRoutes
	Plugin     *PluginAccess
	Editors    *EditorBarrier
	Desktop    *DesktopLogin
}
type Host struct {
	federated *FederatedLogin
	cfg       Config
	prefix    string
}
type Principal struct {
	Account   protocol.Account
	OwnerID   string
	Actor     protocol.Actor
	Token     string `json:"-"`
	authority Authority
	peer      *peerAuthorization
	plugin    *pluginAuthorization
}

// Refresh rechecks an established application session after expensive local
// work, before publishing a response or a business mutation. A temporary Core
// outage remains distinct from revoked authorization.
func (p Principal) Refresh(ctx context.Context) error {
	if p.plugin != nil {
		return p.refreshPlugin(ctx)
	}
	if p.peer != nil {
		return p.refreshPeer(ctx)
	}
	if p.authority == nil {
		return fault.New(503, "core_identity_unavailable", "Core 账号服务未连接")
	}
	s, err := p.authority.Introspect(ctx, p.Token)
	if err != nil {
		return upstream(err)
	}
	if !s.Account.Active || s.Account.ID != p.Account.ID || s.Account.Role != p.Account.Role || s.ID == "" || s.Expires <= time.Now().Unix() || p.Actor.SessionID == nil || s.ID != *p.Actor.SessionID {
		return fault.New(401, "unauthorized", "Core 应用会话已失效，请保留输入后重新连接")
	}
	return verifyOwnerMapping(ctx, p.authority, p.Account.ID, p.OwnerID)
}

type principalKey struct{}

func Current(ctx context.Context) (Principal, error) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return Principal{}, fault.New(401, "unauthorized", "请先登录")
	}
	return p, nil
}
func New(cfg Config) (*Host, error) {
	if _, err := httpguard.Origin(cfg.Origin); err != nil {
		return nil, err
	}
	if _, err := httpguard.Origin(cfg.CoreOrigin); err != nil {
		return nil, err
	}
	if cfg.Core == nil || len(cfg.SessionSecret) < 32 {
		return nil, fmt.Errorf("需要持久的应用身份与会话密钥")
	}
	if cfg.Desktop != nil {
		if cfg.Desktop.AccountID == "" || cfg.Desktop.Issue == nil || cfg.Desktop.Title == "" {
			return nil, fmt.Errorf("本机进入需要完整的原账号绑定")
		}
		copy := *cfg.Desktop
		if copy.HomePath == "" {
			copy.HomePath = "/"
		}
		home, err := url.Parse(copy.HomePath)
		if err != nil || !strings.HasPrefix(copy.HomePath, "/") || strings.HasPrefix(copy.HomePath, "//") || home.Host != "" || home.Scheme != "" || home.RawQuery != "" || home.Fragment != "" || strings.ContainsAny(copy.HomePath, "\\\r\n") {
			return nil, fmt.Errorf("本地进入首页必须是本应用路径")
		}
		cfg.Desktop = &copy
	}
	id := cfg.Core.ApplicationID()
	if !strings.HasPrefix(id, "dsh-") || strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return nil, fmt.Errorf("应用身份无效")
	}
	cfg.SessionSecret = append([]byte(nil), cfg.SessionSecret...)
	aliases := map[string]string{}
	owners := map[string]string{}
	for canonical, local := range cfg.OwnerAliases {
		if canonical == "" || local == "" {
			return nil, fmt.Errorf("账号迁移映射无效")
		}
		if prior, ok := owners[local]; ok && prior != canonical {
			return nil, fmt.Errorf("账号迁移映射不能合并不同账号")
		}
		if target, ok := cfg.OwnerAliases[local]; ok && local != canonical && target != local {
			return nil, fmt.Errorf("账号迁移映射不能形成链或环")
		}
		owners[local] = canonical
		aliases[canonical] = local
		if canonical != local {
			if _, ok := cfg.Core.(directoryAuthority); !ok {
				return nil, fmt.Errorf("账号迁移映射需要 Core 公开账号目录核验")
			}
		}
	}
	cfg.OwnerAliases = aliases
	return &Host{cfg: cfg, prefix: strings.ReplaceAll(id, "-", "_")}, nil
}
func (h *Host) csrf(sid string) string {
	m := hmac.New(sha256.New, h.cfg.SessionSecret)
	m.Write([]byte(sid))
	return hex.EncodeToString(m.Sum(nil))
}
func upstream(err error) error {
	var e *client.Error
	if errors.As(err, &e) && (e.Status == 401 || e.Status == 403) {
		return fault.New(401, "core_identity_revoked", "Core 应用会话已失效，请重新登录")
	}
	return fault.New(503, "core_identity_unavailable", "Core 账号服务暂不可用，请保留草稿后重试")
}
func (h *Host) authenticate(r *http.Request) (Principal, error) {
	var p Principal
	if r.Header.Get("Authorization") != "" {
		return h.authenticatePlugin(r)
	}
	cookie, err := r.Cookie(h.prefix + "_session")
	if err != nil || cookie.Value == "" || len(cookie.Value) > 256 {
		return p, fault.New(401, "unauthorized", "请先连接 Core 账号")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s, err := h.cfg.Core.Introspect(ctx, cookie.Value)
	if err != nil {
		return p, upstream(err)
	}
	if !s.Account.Active || s.Account.ID == "" || s.ID == "" || s.Expires <= time.Now().Unix() || (s.Account.Role != "admin" && s.Account.Role != "user") {
		return p, fault.New(401, "unauthorized", "Core 应用会话已失效")
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		if r.Header.Get("Origin") != h.cfg.Origin || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(h.csrf(s.ID))) != 1 {
			return p, fault.New(403, "csrf_required", "请求验证失效，请保留草稿后刷新")
		}
	}
	owner := s.Account.ID
	if mapped := h.cfg.OwnerAliases[owner]; mapped != "" {
		owner = mapped
	}
	if err := verifyOwnerMapping(ctx, h.cfg.Core, s.Account.ID, owner); err != nil {
		return p, err
	}
	sid := s.ID
	p = Principal{Account: s.Account, OwnerID: owner, Token: cookie.Value, Actor: protocol.Actor{UserID: s.Account.ID, PlatformRole: s.Account.Role, AuthKind: "session", Scopes: []string{"studio:read", "studio:private_read", "studio:write"}, SessionID: &sid, Purpose: "studio", Local: true}}
	p.authority = h.cfg.Core
	return p, nil
}

// Handler adds identity routes and protects every /v1 API and unknown private route.
// Public static files and health endpoints can be served before login.
func (h *Host) Handler(business http.Handler) http.Handler {
	mux := http.NewServeMux()
	h.install(mux)
	h.installFederation(mux)
	if h.cfg.PeerRoutes != nil {
		mux.HandleFunc("POST /__core_peer", endpoint(h.receivePeer))
	}
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ready" || r.URL.Path == "/health" || (!strings.HasPrefix(r.URL.Path, "/v1/") && !strings.HasPrefix(r.URL.Path, "/__")) {
			business.ServeHTTP(w, r)
			return
		}
		p, err := h.authenticate(r)
		if err != nil {
			fault.WriteProblem(w, r, err)
			return
		}
		if h.cfg.Editors != nil {
			done, err := h.cfg.Editors.admit(p, r)
			if err != nil {
				fault.WriteProblem(w, r, err)
				return
			}
			defer done()
		}
		business.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}))
	guarded, err := httpguard.Boundary(h.cfg.Origin, mux)
	if err != nil {
		panic(err)
	}
	return guarded
}
func endpoint(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := next(w, r); err != nil {
			fault.WriteProblem(w, r, err)
		}
	}
}
func (h *Host) install(mux *http.ServeMux) {
	h.installDesktopLogin(mux)
	h.installEditors(mux)
	h.installPlugin(mux)
	h.installCoreUI(mux)
	mux.HandleFunc("POST /v1/app/login", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if r.Header.Get("Origin") != h.cfg.Origin {
			return fault.New(403, "invalid_origin", "请求来源无效")
		}
		state := rand.Text()
		if h.cfg.Desktop != nil {
			state = h.desktopState()
		}
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_login_state", Value: state, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 120})
		query := url.Values{"application_id": {h.cfg.Core.ApplicationID()}, "state": {state}}
		applicationOrigin, coreOrigin := h.cfg.Origin, h.cfg.CoreOrigin
		if applicationOrigin == coreOrigin {
			applicationOrigin, coreOrigin = "", ""
		}
		if h.cfg.Desktop != nil {
			jsonio.Write(w, 200, map[string]string{"url": applicationOrigin + "/__desktop/login?state=" + url.QueryEscape(state)})
			return nil
		}
		jsonio.Write(w, 200, map[string]string{"url": coreOrigin + "/v1/identity/authorize?" + query.Encode()})
		return nil
	}))
	mux.HandleFunc("POST /v1/app/session", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if r.Header.Get("Origin") != h.cfg.Origin {
			return fault.New(403, "invalid_origin", "请求来源无效")
		}
		body, err := jsonio.Decode[struct {
			Ticket string `json:"ticket"`
			State  string `json:"state"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		cookie, err := r.Cookie(h.prefix + "_login_state")
		if err != nil || len(body.State) < 16 || len(body.State) > 128 || len(body.Ticket) < 1 || len(body.Ticket) > 256 || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(body.State)) != 1 {
			return fault.New(403, "login_state_invalid", "登录状态已失效，请重新连接 Core")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		value, err := h.cfg.Core.Exchange(ctx, body.Ticket)
		if err != nil {
			return upstream(err)
		}
		s := sha256.Sum256([]byte(value.Token))
		sid := hex.EncodeToString(s[:])
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_login_state", Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_session", Value: value.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 86400})
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_csrf", Value: h.csrf(sid), Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: 86400})
		jsonio.Write(w, 200, map[string]bool{"signed_in": true})
		return nil
	}))
	mux.HandleFunc("GET /v1/auth/me", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"user": map[string]any{"id": p.OwnerID, "username": p.Account.Username, "display_name": p.Account.DisplayName, "email": nil, "avatar_url": nil, "is_platform_admin": p.Account.Role == "admin", "platform_role": p.Account.Role, "revision": p.Account.Revision}, "must_change_password": false, "storage_upgrade_required": false, "session_expires_at": nil, "permission_keys": protocol.PermissionKeys(p.Account.Role)})
		return nil
	}))
	mux.HandleFunc("POST /v1/auth/logout", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := h.cfg.Core.Revoke(ctx, p.Token); err != nil {
			return upstream(err)
		}
		if h.federated != nil {
			http.SetCookie(w, &http.Cookie{Name: h.prefix + "_device", Path: "/__fpl/", HttpOnly: true, MaxAge: -1})
		}
		for _, name := range []string{"_session", "_csrf"} {
			http.SetCookie(w, &http.Cookie{Name: h.prefix + name, Value: "", Path: "/", HttpOnly: name == "_session", MaxAge: -1, SameSite: http.SameSiteStrictMode})
		}
		jsonio.Write(w, 200, map[string]bool{"logged_out": true})
		return nil
	}))
}
