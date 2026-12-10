package apphost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// PluginAccess is a provider-owned binding, not a Core application credential.
// The public plugin.json contains only a random local token. The independent
// Core session remains in go-plugin.json and is checked on every request.
type PluginAccess struct {
	mu                        sync.Mutex
	root, application, origin string
}
type pluginRecord struct {
	Schema      int    `json:"schema_version"`
	Application string `json:"application_id"`
	Origin      string `json:"origin"`
	Account     string `json:"account_id"`
	Digest      string `json:"token_sha256"`
	Session     string `json:"session"`
	ReadOnly    bool   `json:"read_only"`
	Expires     int64  `json:"expires"`
}
type pluginAuthorization struct {
	access *PluginAccess
	digest string
}
type pluginDelegator interface {
	DelegatePlugin(context.Context, string) (client.Credentials, error)
}

func NewPluginAccess(root, application, origin string) (*PluginAccess, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	if _, err := httpguard.Origin(origin); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(application, "dsh-") || strings.Trim(application, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return nil, fmt.Errorf("插件应用身份无效")
	}
	return &PluginAccess{root: root, application: application, origin: origin}, nil
}
func pluginDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Missing, revoked, malformed and foreign records all fail closed. Changing the
// listener endpoint requires explicit re-pairing, never rewriting a token file.
func (a *PluginAccess) read() (pluginRecord, error) {
	var record pluginRecord
	raw, err := privatefile.Read(filepath.Join(a.root, "go-plugin.json"), 8192)
	if err != nil {
		return record, fault.New(401, "plugin_pairing_required", "请在应用中授权并连接此插件")
	}
	if err := json.Unmarshal(raw, &record); err != nil || record.Schema != 1 || record.Application != a.application || record.Origin != a.origin || len(record.Digest) != 64 || record.Account == "" || record.Session == "" || record.Expires <= time.Now().Unix() {
		return pluginRecord{}, fault.New(401, "plugin_pairing_required", "插件连接已失效，请在应用中重新授权")
	}
	return record, nil
}
func (a *PluginAccess) current(digest string) (pluginRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, err := a.read()
	if err != nil {
		return record, err
	}
	if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(digest)) != 1 {
		return pluginRecord{}, fault.New(401, "plugin_credential_required", "插件凭据无效")
	}
	return record, nil
}
func (a *PluginAccess) allows(r *http.Request) bool {
	prefix := "/v1/" + strings.TrimPrefix(a.application, "dsh-")
	p := r.URL.Path
	return p == prefix || strings.HasPrefix(p, prefix+"/") || p == "/v1/files" || strings.HasPrefix(p, "/v1/files/")
}
func (h *Host) authenticatePlugin(r *http.Request) (Principal, error) {
	var p Principal
	a := h.cfg.Plugin
	if a == nil || a.application != h.cfg.Core.ApplicationID() || a.origin != h.cfg.Origin {
		return p, fault.New(401, "plugin_pairing_required", "应用尚未授权此插件")
	}
	// Do not let a browser attach a plugin header to bypass its CSRF contract.
	if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		return p, fault.New(403, "plugin_service_only", "插件凭据仅允许无浏览器凭据的本机请求")
	}
	if !a.allows(r) {
		return p, fault.New(403, "plugin_scope", "此插件只能访问其绑定应用的业务接口")
	}
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") || len(value) < 39 || len(value) > 263 {
		return p, fault.New(401, "plugin_credential_required", "插件凭据无效")
	}
	digest := pluginDigest(strings.TrimPrefix(value, "Bearer "))
	record, err := a.current(digest)
	if err != nil {
		return p, err
	}
	reading := r.Method == "GET" || r.Method == "HEAD"
	if record.ReadOnly && !reading {
		return p, fault.New(403, "plugin_scope", "此插件仅获准读取")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s, err := h.cfg.Core.Introspect(ctx, record.Session)
	if err != nil {
		return p, upstream(err)
	}
	if !s.Account.Active || s.Account.ID != record.Account || s.ID == "" || s.Expires <= time.Now().Unix() || (s.Account.Role != "admin" && s.Account.Role != "user") {
		return p, fault.New(401, "plugin_identity_revoked", "插件账号授权已失效")
	}
	owner := s.Account.ID
	if mapped := h.cfg.OwnerAliases[owner]; mapped != "" {
		owner = mapped
	}
	if err := verifyOwnerMapping(ctx, h.cfg.Core, s.Account.ID, owner); err != nil {
		return p, err
	}
	key := "dsh-plugin-v1"
	scopes := []string{"studio:read", "studio:private_read"}
	if !record.ReadOnly {
		scopes = append(scopes, "studio:write")
	}
	p = Principal{Account: s.Account, OwnerID: owner, Token: record.Session, Actor: protocol.Actor{UserID: s.Account.ID, PlatformRole: s.Account.Role, AuthKind: "management_api_key", APIKeyID: &key, Scopes: scopes, Purpose: "studio"}, authority: h.cfg.Core, plugin: &pluginAuthorization{a, digest}}
	return p, nil
}
func (p Principal) refreshPlugin(ctx context.Context) error {
	record, err := p.plugin.access.current(p.plugin.digest)
	if err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := p.authority.Introspect(probe, record.Session)
	if err != nil {
		return upstream(err)
	}
	if record.Account != p.Account.ID || record.Session != p.Token || !s.Account.Active || s.Account.ID != p.Account.ID || s.Account.Role != p.Account.Role || s.ID == "" || s.Expires <= time.Now().Unix() {
		return fault.New(401, "plugin_identity_revoked", "插件账号授权已失效")
	}
	if _, err := p.plugin.access.current(p.plugin.digest); err != nil {
		return err
	}
	return verifyOwnerMapping(probe, p.authority, p.Account.ID, p.OwnerID)
}

func (h *Host) installPlugin(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/app/plugin", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		if p.plugin != nil || h.cfg.Plugin == nil {
			return fault.New(403, "plugin_approval_required", "需要本应用浏览器会话")
		}
		a := h.cfg.Plugin
		a.mu.Lock()
		record, err := a.read()
		a.mu.Unlock()
		if err != nil || record.Account != p.Account.ID {
			jsonio.Write(w, 200, map[string]any{"connected": false, "application": a.application, "account_id": nil, "read_only": false, "expires": nil})
			return nil
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		s, err := h.cfg.Core.Introspect(ctx, record.Session)
		if err != nil {
			return upstream(err)
		}
		if !s.Account.Active || s.Account.ID != p.Account.ID || s.Expires <= time.Now().Unix() {
			return fault.New(401, "plugin_identity_revoked", "插件账号授权已失效")
		}
		if _, err := a.current(record.Digest); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"connected": true, "application": a.application, "account_id": record.Account, "read_only": record.ReadOnly, "expires": s.Expires})
		return nil
	}))
	for _, method := range []string{"POST", "DELETE"} {
		mux.HandleFunc(method+" /v1/app/plugin", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			a := h.cfg.Plugin
			if p.plugin != nil || a == nil {
				return fault.New(403, "plugin_approval_required", "需要在本应用的已登录页面确认插件授权")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			prior, priorErr := a.read()
			if priorErr == nil && prior.Account != p.Account.ID {
				return fault.New(409, "plugin_account_bound", "此插件已绑定其他账号，请由原账号解除连接")
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := p.Refresh(ctx); err != nil {
				return err
			}
			if r.Method == "DELETE" {
				// Publish a local tombstone before the remote revoke. An outage cannot
				// restore local access, and stopping a plugin never invokes this route.
				if err := privatefile.JSON(filepath.Join(a.root, "go-plugin.json"), pluginRecord{Schema: 1, Application: a.application, Origin: a.origin}); err != nil {
					return err
				}
				if err := os.Remove(filepath.Join(a.root, "plugin.json")); err != nil && !os.IsNotExist(err) {
					return err
				}
				if priorErr == nil {
					if err := h.cfg.Core.Revoke(ctx, prior.Session); err != nil {
						return upstream(err)
					}
				}
				jsonio.Write(w, 200, map[string]bool{"revoked": true})
				return nil
			}
			body, err := jsonio.Decode[struct {
				ReadOnly bool `json:"read_only"`
			}](w, r, 4096)
			if err != nil {
				return err
			}
			core, ok := h.cfg.Core.(pluginDelegator)
			if !ok {
				return fault.New(503, "plugin_pairing_unavailable", "Core 插件授权接口未连接")
			}
			credentials, err := core.DelegatePlugin(ctx, p.Token)
			if err != nil {
				return upstream(err)
			}
			if credentials.Account.ID != p.Account.ID || credentials.Token == "" || credentials.Token == p.Token {
				return fault.New(503, "plugin_pairing_invalid", "Core 插件授权回执无效")
			}
			session, err := h.cfg.Core.Introspect(ctx, credentials.Token)
			if err != nil {
				return upstream(err)
			}
			if session.Account.ID != p.Account.ID || !session.Account.Active || session.Expires <= time.Now().Unix() {
				return fault.New(503, "plugin_pairing_invalid", "Core 插件会话无效")
			}
			token := rand.Text() + rand.Text()
			record := pluginRecord{1, a.application, a.origin, p.Account.ID, pluginDigest(token), credentials.Token, body.ReadOnly, session.Expires}
			if err := privatefile.JSON(filepath.Join(a.root, "go-plugin.json"), record); err != nil {
				return err
			}
			if err := privatefile.JSON(filepath.Join(a.root, "plugin.json"), map[string]string{"endpoint": a.origin, "token": token}); err != nil {
				return err
			}
			if priorErr == nil {
				_ = h.cfg.Core.Revoke(ctx, prior.Session)
			}
			jsonio.Write(w, 200, map[string]any{"connected": true, "application": a.application, "account_id": p.Account.ID, "read_only": body.ReadOnly, "expires": session.Expires})
			return nil
		}))
	}
}
