package apphost

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/protocol"
)

type DesktopLogin struct {
	AccountID string
	Title     string
	HomePath  string
	Issue     func(context.Context) (client.Credentials, error)
}
type desktopEntryRecord struct {
	Schema                                                          int
	Instance, Application, Account, CoreOrigin, Origin, BridgeToken string
}

func (d Definition) enableLocalDesktop(ctx context.Context, root, path string) error {
	owner, err := d.ownedForMaintenance(root)
	if err != nil {
		return err
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if current, err := d.ownedForMaintenance(root); err != nil || current != owner {
		return fmt.Errorf("本机入口配置期间应用归属变化")
	}
	if !owner.Bound {
		return fmt.Errorf("本机入口需要原安装账号绑定")
	}
	installed, err := readInstallation(root)
	if err != nil {
		return err
	}
	raw, err := privatefile.Read(path, 16<<10)
	if err != nil {
		return err
	}
	var grant protocol.InstallationGrant
	if json.Unmarshal(raw, &grant) != nil || grant.Version != 1 || grant.Client == nil || grant.Client.ID != d.ApplicationID || grant.AccountID != installed.AccountID || grant.Origin != installed.CoreOrigin || grant.ApplicationOrigin != installed.ApplicationOrigin || grant.Bridge.ID != installed.BridgeID {
		return fmt.Errorf("本机入口与原账号安装回执不一致")
	}
	config, err := readIdentity(filepath.Join(root, "identity.json"), d.ApplicationID)
	if err != nil {
		return err
	}
	if config.Origin != grant.Origin || subtle.ConstantTimeCompare([]byte(config.Token), []byte(grant.Client.Token)) != 1 {
		return fmt.Errorf("本机应用原凭据变化")
	}
	sdk, err := client.New(config.Origin, config.ID, config.Token)
	if err != nil {
		return err
	}
	defer sdk.CloseIdleConnections()
	verified, err := sdk.VerifyInstallation(ctx, grant.AccountID, grant.ApplicationOrigin, grant.Bridge.Token)
	if err != nil {
		return err
	}
	if verified != installed.InstallationBinding {
		return fmt.Errorf("本机入口原账号核对失败")
	}
	record := desktopEntryRecord{1, owner.Instance, d.ApplicationID, grant.AccountID, grant.Origin, grant.ApplicationOrigin, grant.Bridge.Token}
	file := filepath.Join(root, "desktop-entry.json")
	if prior, e := privatefile.Read(file, 16<<10); e == nil {
		var old desktopEntryRecord
		if json.Unmarshal(prior, &old) != nil || old != record {
			return fmt.Errorf("已有本机身份绑定变化")
		}
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	return privatefile.JSON(file, record)
}

func (d Definition) desktopLogin(root string, owner serviceOwner, origin string, core *client.Client) (*DesktopLogin, error) {
	raw, err := privatefile.Read(filepath.Join(root, "desktop-entry.json"), 16<<10)
	if err != nil {
		return nil, fmt.Errorf("原本机进入配置不可用")
	}
	var record desktopEntryRecord
	if json.Unmarshal(raw, &record) != nil || record.Schema != 1 || record.Instance != owner.Instance || record.Application != d.ApplicationID || record.Origin != origin || len(record.BridgeToken) < 32 || !owner.Bound {
		return nil, fmt.Errorf("本机进入配置归属不符")
	}
	installed, err := readInstallation(root)
	if err != nil {
		return nil, err
	}
	if record.CoreOrigin != installed.CoreOrigin || record.Account != installed.AccountID || record.Origin != installed.ApplicationOrigin {
		return nil, fmt.Errorf("原本机身份与安装归属不符")
	}
	title, home := d.desktopPresentation()
	return &DesktopLogin{AccountID: record.Account, Title: title, HomePath: home, Issue: func(ctx context.Context) (client.Credentials, error) {
		return core.LocalDesktopSession(ctx, record.BridgeToken)
	}}, nil
}

func (d Definition) desktopPresentation() (string, string) {
	title, home := d.DisplayName, d.HomePath
	if title == "" {
		title = map[string]string{"dsh-visual-workshop": "视觉创作工坊", "dsh-video-editor": "剪辑工坊", "dsh-presentation-workshop": "演示工坊", "dsh-thought-workshop": "思绪工坊", "dsh-galgame-workshop": "Galgame 工坊", "dsh-audio-annotation": "录音标注工坊"}[d.ApplicationID]
		if title == "" {
			title = "创作工坊"
		}
	}
	if home == "" {
		home = "/apps/" + strings.TrimPrefix(d.ApplicationID, "dsh-")
	}
	return title, home
}

func (h *Host) desktopState() string {
	stamp := strconv.FormatInt(time.Now().Unix(), 36)
	value := rand.Text() + "." + stamp
	m := hmac.New(sha256.New, h.cfg.SessionSecret)
	m.Write([]byte("desktop-login-v1\x00" + value))
	return value + "." + hex.EncodeToString(m.Sum(nil))
}
func (h *Host) validDesktopState(value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || len(parts[0]) < 16 {
		return false
	}
	stamp, err := strconv.ParseInt(parts[1], 36, 64)
	age := time.Now().Unix() - stamp
	if err != nil || age < 0 || age > 120 {
		return false
	}
	m := hmac.New(sha256.New, h.cfg.SessionSecret)
	m.Write([]byte("desktop-login-v1\x00" + parts[0] + "." + parts[1]))
	return subtle.ConstantTimeCompare([]byte(parts[2]), []byte(hex.EncodeToString(m.Sum(nil)))) == 1
}

func (h *Host) installDesktopLogin(mux *http.ServeMux) {
	// The source desktop shell opens this address directly, so local entry does
	// not require visiting an additional Core sign-in screen first.
	mux.HandleFunc("GET /__desktop/entry", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if h.cfg.Desktop == nil {
			return fault.New(404, "desktop_entry_unavailable", "此实例未开启桌面本地进入")
		}
		state := h.desktopState()
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_login_state", Value: state, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 120})
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/__desktop/login?state="+url.QueryEscape(state), http.StatusSeeOther)
		return nil
	}))
	// Refresh only the short-lived browser challenge immediately before an
	// explicit click. This creates no session and confers no account grant.
	// The custom same-origin header cannot be sent by cross-site navigation;
	// cross-origin scripts would need a CORS preflight, which is never allowed.
	mux.HandleFunc("GET /__desktop/challenge", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if h.cfg.Desktop == nil {
			return fault.New(404, "desktop_entry_unavailable", "此实例未开启桌面本地进入")
		}
		if r.Header.Get("X-FPL-Desktop-Entry") != "1" || r.Header.Get("Authorization") != "" || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != h.cfg.Origin {
			return fault.New(403, "invalid_origin", "本地进入需要当前应用页面")
		}
		state := h.desktopState()
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_login_state", Value: state, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 120})
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, map[string]string{"state": state})
		return nil
	}))
	mux.HandleFunc("GET /__desktop/login", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if h.cfg.Desktop == nil {
			return fault.New(404, "desktop_entry_unavailable", "此实例未开启桌面本地进入")
		}
		state := r.URL.Query().Get("state")
		cookie, err := r.Cookie(h.prefix + "_login_state")
		if err != nil || !h.validDesktopState(state) || subtle.ConstantTimeCompare([]byte(state), []byte(cookie.Value)) != 1 {
			return fault.New(403, "login_state_invalid", "登录状态已失效，请从应用重新进入")
		}
		nonce := rand.Text()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self'; connect-src 'self'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'")
		passwordURL := h.cfg.CoreOrigin + "/v1/identity/authorize?" + url.Values{"application_id": {h.cfg.Core.ApplicationID()}, "state": {state}}.Encode()
		view := desktopVisuals(h.cfg.Core.ApplicationID())
		for key, value := range map[string]string{"Title": h.cfg.Desktop.Title, "HomePath": h.cfg.Desktop.HomePath, "Nonce": nonce, "State": state, "PasswordURL": passwordURL, "CSRFCookie": h.prefix + "_csrf"} {
			view[key] = value
		}
		return desktopPage.Execute(w, view)
	}))
	mux.HandleFunc("POST /v1/app/local-session", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if h.cfg.Desktop == nil || h.cfg.Desktop.Issue == nil {
			return fault.New(404, "desktop_entry_unavailable", "此实例未开启桌面本地进入")
		}
		if r.Header.Get("Origin") != h.cfg.Origin || r.Header.Get("Authorization") != "" {
			return fault.New(403, "invalid_origin", "本地进入需要当前应用页面")
		}
		q, err := jsonio.Decode[struct {
			State string `json:"state"`
		}](w, r, 1024)
		if err != nil {
			return err
		}
		cookie, err := r.Cookie(h.prefix + "_login_state")
		if err != nil || !h.validDesktopState(q.State) || subtle.ConstantTimeCompare([]byte(q.State), []byte(cookie.Value)) != 1 {
			return fault.New(403, "login_state_invalid", "登录状态已失效，请重新进入")
		}
		// A valid existing account is retained; local entry never silently switches
		// another logged-in user to the machine owner.
		if _, err := r.Cookie(h.prefix + "_session"); err == nil {
			if _, err = h.authenticate(r); err == nil {
				jsonio.Write(w, 200, map[string]bool{"signed_in": true})
				return nil
			} else {
				var problem *fault.Error
				if !errors.As(err, &problem) || problem.Status != 401 {
					return err
				}
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		value, err := h.cfg.Desktop.Issue(ctx)
		if err != nil {
			return upstream(err)
		}
		accepted := false
		defer func() {
			if !accepted && value.Token != "" {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
				defer cancel()
				_ = h.cfg.Core.Revoke(cleanup, value.Token)
			}
		}()
		current, err := h.cfg.Core.Introspect(ctx, value.Token)
		if err != nil {
			return upstream(err)
		}
		if value.Account.ID != h.cfg.Desktop.AccountID || current.Account.ID != h.cfg.Desktop.AccountID || !current.Account.Active || current.ID == "" || current.Expires <= time.Now().Unix() {
			return fault.New(403, "local_desktop_identity_changed", "本机原身份已变化")
		}
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_login_state", Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_session", Value: value.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 60 * 60})
		http.SetCookie(w, &http.Cookie{Name: h.prefix + "_csrf", Value: h.csrf(current.ID), Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 60 * 60})
		accepted = true
		jsonio.Write(w, 200, map[string]bool{"signed_in": true})
		return nil
	}))
}
