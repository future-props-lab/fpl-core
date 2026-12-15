// Package embedded supplies product-owned Core capabilities without a Core
// daemon or listener. All mutable identity, model and execution state belongs
// to the application's configured data root.
package embedded

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/assistantturn"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/httpapi"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/peer"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

// Provider is stateless; each Open owns one independent capability store.
type Provider struct{}
type workspace struct {
	Version              int                              `json:"version"`
	Instance             string                           `json:"instance"`
	Application          identity.LocalDesktopApplication `json:"application"`
	SourceHandoverSHA256 string                           `json:"source_handover_sha256,omitempty"`
}

func (workspace) Format(s fmt.State, _ rune) { io.WriteString(s, "[private embedded workspace]") }

func validate(c apphost.EmbeddedConfig) error {
	if !filepath.IsAbs(c.Root) || filepath.Clean(c.Root) != c.Root || c.ApplicationID == "" {
		return fmt.Errorf("嵌入式工作空间配置无效")
	}
	_, err := httpguard.Origin(c.Origin)
	return err
}

// Initialize only publishes a new root. No existing account, model config,
// unfinished task, source publication or credential is adopted or overwritten.
func (Provider) Initialize(ctx context.Context, c apphost.EmbeddedConfig) (out protocol.InstallationGrant, resultErr error) {
	if err := validate(c); err != nil {
		return out, err
	}
	if _, err := os.Lstat(c.Root); err == nil {
		return out, fmt.Errorf("嵌入式工作空间已存在；禁止替换原身份")
	} else if !os.IsNotExist(err) {
		return out, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(c.Root), ".fpl-capabilities-*")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(stage)
	stage, err = filepath.EvalSymlinks(stage)
	if err != nil {
		return out, err
	}
	for _, name := range []string{"identity", "accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(stage, name), 0700); err != nil {
			return out, err
		}
	}
	accounts, err := identity.InitializeWorkspace(ctx, filepath.Join(stage, "identity"))
	if err != nil {
		return out, err
	}
	defer func() {
		if accounts != nil {
			resultErr = errors.Join(resultErr, accounts.Close())
		}
	}()
	all, err := accounts.Accounts(ctx)
	if err != nil || len(all) != 1 {
		return out, fmt.Errorf("新工作空间的本机身份不唯一")
	}
	profiles, err := tenants.New(stage)
	if err != nil {
		return out, err
	}
	defer profiles.Close()
	if err = profiles.Prepare(ctx, all[0]); err != nil {
		return out, err
	}
	for _, name := range []string{"peers", "credentials"} {
		path := filepath.Join(stage, "identity", name)
		if err = os.Mkdir(path, 0700); err != nil {
			return out, err
		}
		if _, err = secrets.Initialize(path); err != nil {
			return out, err
		}
	}
	w := workspace{Version: 1, Instance: rand.Text(), Application: identity.LocalDesktopApplication{AccountID: all[0].ID, CoreOrigin: c.Origin, Application: identity.Application{ID: c.ApplicationID, Origin: c.Origin, Callback: "/apps/auth/callback"}, ClientToken: rand.Text() + rand.Text(), Bridge: protocol.InstallationBridge{ID: uuid.NewString(), Name: "本机工作空间", Token: rand.Text() + rand.Text()}}}
	if err = codeagents.Initialize(stage, w.Instance); err != nil {
		return out, err
	}
	out, err = accounts.ConfigureLocal(ctx, w.Application)
	if err != nil {
		return out, err
	}
	if err = privatefile.JSON(filepath.Join(stage, "embedded-workspace.json"), w); err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if err = accounts.Close(); err != nil {
		return out, err
	}
	accounts = nil
	return out, privatefile.PublishDirectory(stage, c.Root)
}

func read(c apphost.EmbeddedConfig) (workspace, error) {
	var w workspace
	if err := validate(c); err != nil {
		return w, err
	}
	if _, err := privatefile.CheckRoot(c.Root); err != nil {
		return w, err
	}
	raw, err := privatefile.Read(filepath.Join(c.Root, "embedded-workspace.json"), 64<<10)
	if err != nil {
		return w, err
	}
	if json.Unmarshal(raw, &w) != nil || w.Version != 1 || w.Instance == "" || w.Application.Application.ID != c.ApplicationID || w.Application.Application.Origin != c.Origin || w.Application.CoreOrigin != c.Origin {
		return w, fmt.Errorf("嵌入式工作空间身份或地址不一致")
	}
	return w, nil
}

func (Provider) Open(ctx context.Context, c apphost.EmbeddedConfig) (out *apphost.EmbeddedRuntime, resultErr error) {
	w, err := read(c)
	if err != nil {
		return nil, err
	}
	lock, err := lifecycle.Acquire(c.Root)
	if err != nil {
		return nil, err
	}
	cleanup := []func() error{lock.Close}
	closeAll := sync.OnceValue(func() error {
		var err error
		for i := len(cleanup) - 1; i >= 0; i-- {
			err = errors.Join(err, cleanup[i]())
		}
		return err
	})
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, closeAll())
		}
	}()
	accounts, err := identity.Open(ctx, filepath.Join(c.Root, "identity"))
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, accounts.Close)
	if err = tenants.CheckSourceImportGate(c.Root); err != nil {
		return nil, err
	}
	imports, err := accounts.SourceImportDigests(ctx)
	if err != nil || len(imports) != 0 {
		return nil, fmt.Errorf("原身份迁入尚未完成；不能以新工作空间代替")
	}
	a, err := accounts.Account(ctx, w.Application.AccountID)
	if err != nil {
		return nil, err
	}
	if a.Legacy || !a.Active || a.MustChangePassword {
		return nil, fmt.Errorf("本机账号状态不可用")
	}
	var handover *sourceHandover
	if w.SourceHandoverSHA256 != "" {
		handover, err = verifyHandover(ctx, c, w)
		if err != nil {
			return nil, err
		}
	}
	var historyReady *publicHistory
	if handover != nil {
		historyReady, err = verifyPublicHistory(ctx, c, w, *handover)
		if err != nil {
			return nil, err
		}
	}
	if _, err = accounts.Client(ctx, c.ApplicationID, w.Application.ClientToken); err != nil {
		return nil, err
	}
	if _, err = accounts.VerifyInstallation(ctx, protocol.InstallationProof{AccountID: a.ID, ApplicationID: c.ApplicationID, ApplicationOrigin: c.Origin, BridgeToken: w.Application.Bridge.Token}); err != nil {
		return nil, err
	}
	credentialCipher, err := secrets.Load(filepath.Join(c.Root, "identity", "credentials"))
	if err != nil {
		return nil, err
	}
	if _, err = accounts.VerifyCredentials(ctx, credentialCipher); err != nil {
		return nil, err
	}
	peerCipher, err := secrets.Load(filepath.Join(c.Root, "identity", "peers"))
	if err != nil {
		return nil, err
	}
	profiles, err := tenants.New(c.Root)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, profiles.Close)
	keys := &identity.Keys{Store: accounts, Cipher: credentialCipher}
	profiles.AuthorizeCredential = accounts.ModelTaskAuthorizer(keys.AuthorizeTask)
	issuer := os.Getenv("FPL_IDENTITY_ISSUER")
	sealed, err := accounts.Transferred(ctx, w.Application.AccountID)
	if err != nil {
		return nil, err
	}
	if sealed {
		accepted, err := accounts.VerifyTransferredSource(ctx, w.Application.AccountID, c.ApplicationID, w.SourceHandoverSHA256, issuer)
		if err != nil || !accepted {
			return nil, fmt.Errorf("转移回执与当前身份服务不一致")
		}
	}
	var login *apphost.FederatedLogin
	if issuer != "" {
		if !apphost.SupportedLocalIssuer(issuer) || (handover != nil && !sealed) {
			return nil, fmt.Errorf("当前实例不支持此 FPL 认证配置")
		}
		login = &apphost.FederatedLogin{Required: sealed}
		cleanup = append(cleanup, watchOffline(accounts, issuer))
		login.Resume = func(ctx context.Context, old, next string) (string, error) {
			v, e := accounts.ResumeDevice(ctx, issuer, c.ApplicationID, old, next)
			return v.Token, e
		}
		login.SignIn = func(ctx context.Context, subject, name, device string) (string, error) {
			v, e := accounts.FederatedLogin(ctx, issuer, subject, name, c.ApplicationID, profiles.Prepare)
			if e != nil {
				return "", e
			}
			if e = accounts.RememberDevice(ctx, v.Token, device); e != nil {
				_ = accounts.Revoke(ctx, v.Token)
				return "", e
			}
			return v.Token, nil
		}
	}
	profiles.Authorize = func(ctx context.Context, account, application string) error {
		moved, err := accounts.Transferred(ctx, account)
		if err != nil {
			return err
		}
		if moved {
			return fault.New(403, "forbidden", "数据所有权已转移")
		}
		if (account != w.Application.AccountID && (login == nil || !accounts.FederatedAccount(ctx, account, issuer))) || (application != c.ApplicationID && application != "core") {
			return fault.New(403, "forbidden", "请求不属于本工作空间")
		}
		current, err := accounts.Account(ctx, account)
		if err != nil {
			return err
		}
		if !current.Active || current.MustChangePassword {
			return fault.New(403, "forbidden", "账号状态已变化")
		}
		if application == "core" {
			return nil
		}
		allowed, err := accounts.HasGrant(ctx, account, application)
		if err != nil {
			return err
		}
		if !allowed {
			return fault.New(403, "forbidden", "应用授权已撤销")
		}
		return nil
	}
	if !sealed {
		if _, err = profiles.Open(ctx, a); err != nil {
			return nil, err
		}
	}
	agents, err := codeagents.Open(c.Root, w.Instance, codeagents.ProcessProbe{Python: os.Getenv("FPL_AGENT_ENGINE_PYTHON"), Script: os.Getenv("FPL_AGENT_ENGINE_SCRIPT"), ToolDirectory: os.Getenv("FPL_AGENT_ENGINE_TOOL_DIRECTORY")})
	if err != nil {
		return nil, err
	}
	turns := assistantturn.NewRuntime(agents)
	cleanup = append(cleanup, turns.Close)
	actions := assistantaction.New()
	cleanup = append(cleanup, actions.Close)
	mux := http.NewServeMux()
	api := httpapi.Identity{Store: accounts, Keys: keys, Invitations: &identity.Invitations{Store: accounts, Cipher: credentialCipher}, Origin: c.Origin, Peers: &peer.Issuer{Accounts: accounts, Cipher: peerCipher}, PrepareAccount: profiles.Prepare, CancelAccount: profiles.Revoke}
	if !sealed {
		api.LocalDesktop = &httpapi.LocalDesktop{Applications: map[string]identity.LocalDesktopApplication{c.ApplicationID: w.Application}, CheckRuntime: func(ctx context.Context) error {
			current, err := read(c)
			if err != nil || current != w {
				return fmt.Errorf("本机工作空间归属已变化")
			}
			return ctx.Err()
		}}
	}
	api.Install(mux)
	business := httpapi.Business{Identity: api, Tenants: profiles, Agents: agents, Turns: turns, Actions: actions}
	if handover != nil {
		if historyReady == nil {
			business.AdmitRPC = handoverAdmitRPC
		} else {
			fresh := publicHistoryFresh(c, *historyReady)
			business.AdmitRPC = func(ctx context.Context, _ string, _ string, method string) error {
				if publicHistoryMethod(method) {
					return fresh(ctx)
				}
				return ctx.Err()
			}
		}
		if err = installHandover(ctx, mux, api, c, w, *handover); err != nil {
			return nil, err
		}
	}
	hub := business.Install(mux)
	cleanup = append(cleanup, func() error { hub.Close(); return nil })
	for _, path := range []string{"GET /ready", "GET /health"} {
		mux.HandleFunc(path, func(rw http.ResponseWriter, r *http.Request) {
			code := 200
			if profiles.Stopping() || profiles.PendingOutcomes()+actions.PendingOutcomes() > 0 {
				code = 503
			}
			jsonio.Write(rw, code, map[string]any{"application": "dsh-core", "service": "fpl-core", "runtime": "go", "mode": "embedded", "instance": w.Instance, "ready": code == 200})
		})
	}
	var routed http.Handler = mux
	if handover != nil && historyReady == nil {
		routed = handoverBoundary(routed)
	}
	if historyReady != nil {
		routed = publicHistoryBoundary(routed, publicHistoryFresh(c, *historyReady))
	}
	handler := httpapi.Boundary(c.Origin, routed)
	sdk, err := client.NewInProcess(c.Origin, c.ApplicationID, w.Application.ClientToken, handler)
	if err != nil {
		return nil, err
	}
	return &apphost.EmbeddedRuntime{Federated: login, Core: sdk, Identity: handler, Close: closeAll}, nil
}
