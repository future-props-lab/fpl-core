package apphost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const DevelopmentIssuer = "http://127.0.0.1:18080"
const PersonalIssuer = "http://127.0.0.1:18081"

func SupportedLocalIssuer(value string) bool {
	return value == DevelopmentIssuer || value == PersonalIssuer
}

type FederatedLogin struct {
	Required bool
	SignIn   func(context.Context, string, string, string) (string, error)
	Resume   func(context.Context, string, string) (string, error)
}
type pendingLogin struct {
	verifier, nonce string
	expires         time.Time
}
type loginFlows struct {
	sync.Mutex
	pending map[string]pendingLogin
}

func (f *loginFlows) take(state string) (pendingLogin, bool) {
	f.Lock()
	defer f.Unlock()
	v, ok := f.pending[state]
	delete(f.pending, state)
	return v, ok && time.Now().Before(v.expires)
}

func (h *Host) installFederation(mux *http.ServeMux) {
	if h.federated == nil {
		return
	}
	flows := loginFlows{pending: make(map[string]pendingLogin)}
	issuer := os.Getenv("FPL_IDENTITY_ISSUER")
	if !SupportedLocalIssuer(issuer) {
		return
	}
	app := h.cfg.Core.ApplicationID()
	mux.HandleFunc("GET /__fpl/register", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, issuer+"/signup/"+strings.TrimPrefix(app, "dsh-"), http.StatusSeeOther)
	})

	cookieName := h.prefix + "_oidc"
	cfg := oauth2.Config{ClientID: app, RedirectURL: h.cfg.Origin + "/__fpl/callback", Scopes: []string{oidc.ScopeOpenID, "profile"}, Endpoint: oauth2.Endpoint{AuthURL: issuer + "/login/oauth/authorize", TokenURL: issuer + "/api/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}}
	mux.HandleFunc("GET /__fpl/login", func(w http.ResponseWriter, r *http.Request) {
		state := rand.Text()
		v := pendingLogin{oauth2.GenerateVerifier(), rand.Text(), time.Now().Add(10 * time.Minute)}
		flows.Lock()
		for k, p := range flows.pending {
			if time.Now().After(p.expires) {
				delete(flows.pending, k)
			}
		}
		if len(flows.pending) >= 128 {
			flows.Unlock()
			http.Error(w, "请稍后再试", 429)
			return
		}
		flows.pending[state] = v
		flows.Unlock()
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: state, Path: "/__fpl/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
		http.Redirect(w, r, cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(v.verifier), oidc.Nonce(v.nonce)), 303)
	})
	mux.HandleFunc("GET /__fpl/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		c, e := r.Cookie(cookieName)
		if e != nil || c.Value != q.Get("state") || q.Get("code") == "" {
			http.Error(w, "请重新发起 FPL 登录", 400)
			return
		}
		v, ok := flows.take(c.Value)
		if !ok {
			http.Error(w, "登录请求已过期", 400)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/__fpl/", MaxAge: -1, HttpOnly: true})
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		ctx = oidc.ClientContext(ctx, &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }})
		token, e := cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(v.verifier))
		if e != nil {
			http.Error(w, "FPL 登录交换失败", 502)
			return
		}
		raw, _ := token.Extra("id_token").(string)
		id, e := oidc.NewVerifier(issuer, oidc.NewRemoteKeySet(ctx, issuer+"/.well-known/jwks"), &oidc.Config{ClientID: app}).Verify(ctx, raw)
		if e != nil || id.Nonce != v.nonce || id.Subject == "" {
			http.Error(w, "FPL 身份验证失败", 403)
			return
		}
		var profile struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
			Owner       string `json:"owner"`
		}
		if id.Claims(&profile) != nil || profile.Owner != "fpl" {
			http.Error(w, "账号不属于 FPL", 403)
			return
		}
		if profile.DisplayName == "" {
			profile.DisplayName = profile.Name
		}
		device := rand.Text() + rand.Text()
		session, e := h.federated.SignIn(ctx, id.Subject, profile.DisplayName, device)
		if e != nil {
			http.Error(w, "无法打开工坊账号", 403)
			return
		}
		h.publishLogin(w, session, device)
		target := "/"
		if h.cfg.Desktop != nil {
			target = h.cfg.Desktop.HomePath
		}
		http.Redirect(w, r, target, 303)
	})

	mux.HandleFunc("POST /__fpl/resume", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != h.cfg.Origin || r.Header.Get("X-FPL-Desktop-Entry") != "1" {
			http.Error(w, "请求来源无效", 403)
			return
		}
		c, err := r.Cookie(h.prefix + "_device")
		if err != nil {
			http.Error(w, "请先在此设备登录", 401)
			return
		}
		probe, err := http.NewRequestWithContext(r.Context(), "GET", issuer+"/.well-known/openid-configuration", nil)
		if err != nil {
			return
		}
		client := http.Client{Timeout: 3 * time.Second}
		resp, err := client.Do(probe)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				http.Error(w, "账号中心在线，请使用 FPL 登录", 409)
				return
			}
		}
		device := rand.Text() + rand.Text()
		session, err := h.federated.Resume(r.Context(), c.Value, device)
		if err != nil {
			http.Error(w, "本机授权已失效", 401)
			return
		}
		h.publishLogin(w, session, device)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Host) publishLogin(w http.ResponseWriter, session, device string) {
	http.SetCookie(w, &http.Cookie{Name: h.prefix + "_device", Value: device, Path: "/__fpl/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 400 * 86400})
	hash := sha256.Sum256([]byte(session))
	http.SetCookie(w, &http.Cookie{Name: h.prefix + "_session", Value: session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 2592000})
	http.SetCookie(w, &http.Cookie{Name: h.prefix + "_csrf", Value: h.csrf(hex.EncodeToString(hash[:])), Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: 2592000})
}
