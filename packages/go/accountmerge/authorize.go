package accountmerge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"golang.org/x/oauth2"
	"net"
	"net/http"
	"os"
	"time"
)

var issuer = func() string {
	value := os.Getenv("FPL_IDENTITY_ISSUER")
	if value == "" {
		return apphost.DevelopmentIssuer
	}
	return value
}()

// The selected provider is stopped. Use its registered callback and an
// ephemeral loopback listener. No password or token is accepted on stdin.
func authorize(ctx context.Context, p Provider, label string) (principal, error) {
	if !apphost.SupportedLocalIssuer(issuer) {
		return principal{}, errors.New("不支持的本机身份服务")
	}
	addr := fmt.Sprintf("127.0.0.1:%d", p.Port+10000)
	ln, e := net.Listen("tcp", addr)
	if e != nil {
		return principal{}, errors.New("账号验证端口被占用")
	}
	defer ln.Close()
	origin := "http://" + addr
	verifier, state, nonce := oauth2.GenerateVerifier(), rand.Text(), rand.Text()
	cfg := oauth2.Config{ClientID: p.App, RedirectURL: origin + "/__fpl/callback", Scopes: []string{"openid", "profile"}, Endpoint: oauth2.Endpoint{AuthURL: issuer + "/login/oauth/authorize", TokenURL: issuer + "/api/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}}
	cookieName := "fpl_confirm_" + state[:12]
	done := make(chan principal, 1)
	mux := http.NewServeMux()
	start := "/confirm/" + rand.Text()
	mux.HandleFunc("GET "+start, func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: state, Path: "/__fpl/callback", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 900})
		http.Redirect(w, r, cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce), oauth2.SetAuthURLParam("prompt", "login")), 303)
	})
	mux.HandleFunc("GET /__fpl/callback", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || c.Value != state || r.URL.Query().Get("state") != state || r.URL.Query().Get("code") == "" {
			http.Error(w, "无效的验证请求", 400)
			return
		}
		req, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		req = oidc.ClientContext(req, &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
		tok, err := cfg.Exchange(req, r.URL.Query().Get("code"), oauth2.VerifierOption(verifier))
		if err != nil {
			http.Error(w, "验证失败，请重新打开确认地址", 403)
			return
		}
		raw, _ := tok.Extra("id_token").(string)
		id, err := oidc.NewVerifier(issuer, oidc.NewRemoteKeySet(req, issuer+"/.well-known/jwks"), &oidc.Config{ClientID: p.App}).Verify(req, raw)
		var user struct{ Owner, Name string }
		if err != nil || id.Nonce != nonce || id.Subject == "" || id.Claims(&user) != nil || user.Owner != "fpl" || user.Name == "" {
			http.Error(w, "FPL 身份不匹配", 403)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/__fpl/callback", MaxAge: -1, HttpOnly: true})
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "%s身份验证完成，请返回维护工具核对预览。", label)
		select {
		case done <- principal{id.Subject, user.Name}:
		default:
		}
	})
	handler, e := httpguard.Boundary(origin, mux)
	if e != nil {
		return principal{}, e
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 20 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- server.Serve(ln) }()
	defer server.Close()
	fmt.Printf("请在本机浏览器验证%s账号 %s%s\n", label, origin, start)
	select {
	case user := <-done:
		finish, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if e = server.Shutdown(finish); e != nil {
			return principal{}, e
		}
		return user, nil
	case <-ctx.Done():
		return principal{}, ctx.Err()
	case e := <-errc:
		return principal{}, e
	}
}
