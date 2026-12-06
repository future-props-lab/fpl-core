// fpl-core is the native public service entry. It never delegates ordinary business APIs to Python.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/future-props-lab/fpl-core/apphost"
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/assistantturn"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/httpapi"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/peer"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const version = "0.6.0-dev"

type owner struct {
	Schema   int    `json:"schema_version"`
	Service  string `json:"service"`
	Runtime  string `json:"runtime"`
	Instance string `json:"instance"`
	Agents   bool   `json:"agent_runtime,omitempty"`
}

func initialize(ctx context.Context, root string) error {
	if _, err := os.Lstat(root); err == nil {
		return fmt.Errorf("初始化目标已存在；请使用新目录或显式迁入")
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(root)
	if _, err := os.Stat(parent); err != nil {
		return fmt.Errorf("初始化父目录不可用: %w", err)
	}
	stage, err := os.MkdirTemp(parent, ".fpl-core-init-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	stage, err = filepath.EvalSymlinks(stage)
	if err != nil {
		return err
	}
	for _, name := range []string{"identity", "accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(stage, name), 0700); err != nil {
			return err
		}
	}
	accounts, err := identity.Initialize(ctx, filepath.Join(stage, "identity"))
	if err != nil {
		return err
	}
	localOwner, err := accounts.LocalOwner(ctx)
	if err != nil {
		accounts.Close()
		return err
	}
	if err := accounts.Close(); err != nil {
		return err
	}
	if err := tenants.InitializeProfile(ctx, stage, localOwner.ID); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(stage, "identity", "peers"), 0700); err != nil {
		return err
	}
	if _, err := secrets.Initialize(filepath.Join(stage, "identity", "peers")); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(stage, "identity", "credentials"), 0700); err != nil {
		return err
	}
	if _, err := secrets.Initialize(filepath.Join(stage, "identity", "credentials")); err != nil {
		return err
	}
	instance := rand.Text()
	if err := codeagents.Initialize(stage, instance); err != nil {
		return err
	}
	if err := privatefile.JSON(filepath.Join(stage, "owner.json"), owner{Schema: 1, Service: "fpl-core", Runtime: "go", Instance: instance, Agents: true}); err != nil {
		return err
	}
	if _, err := os.Lstat(root); err == nil {
		return fmt.Errorf("初始化目标已由其他操作创建")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return privatefile.PublishDirectory(stage, root)
}

type ownedStorage struct {
	Path   string
	Record owner
}

func ownedRoot(root string) (ownedStorage, error) {
	canonical, err := privatefile.CheckRoot(root)
	if err != nil {
		return ownedStorage{}, err
	}
	root = canonical
	if _, err := os.Lstat(filepath.Join(root, ".storage-paused")); err == nil {
		return ownedStorage{}, fmt.Errorf("Core 存储仍处于停写状态")
	} else if !os.IsNotExist(err) {
		return ownedStorage{}, err
	}
	data, err := privatefile.Read(filepath.Join(root, "owner.json"), 4096)
	if err != nil {
		return ownedStorage{}, fmt.Errorf("Core 存储归属记录不可用")
	}
	var record owner
	if err := json.Unmarshal(data, &record); err != nil || record.Schema != 1 || record.Service != "fpl-core" || record.Runtime != "go" || record.Instance == "" {
		return ownedStorage{}, fmt.Errorf("Core 存储归属或版本不匹配")
	}
	return ownedStorage{Path: root, Record: record}, nil
}
func upgrade(ctx context.Context, root string) error {
	stored, err := ownedRoot(root)
	if err != nil {
		return err
	}
	root = stored.Path
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := identity.Upgrade(ctx, filepath.Join(root, "identity")); err != nil {
		return err
	}
	accounts, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		return err
	}
	defer accounts.Close()
	if err := upgradeIdentityCredentials(ctx, root, accounts); err != nil {
		return err
	}
	profiles, err := tenants.New(root)
	if err != nil {
		return err
	}
	defer profiles.Close()
	items, err := accounts.Accounts(ctx)
	if err != nil {
		return err
	}
	for _, a := range items {
		if err := profiles.Upgrade(ctx, a); err != nil {
			return err
		}
	}
	if err := codeagents.Upgrade(root, stored.Record.Instance, stored.Record.Agents); err != nil {
		return err
	}
	raw, err := privatefile.Read(filepath.Join(root, "owner.json"), 4096)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	fields["agent_runtime"] = json.RawMessage("true")
	return privatefile.JSON(filepath.Join(root, "owner.json"), fields)
}

func upgradeIdentityCredentials(ctx context.Context, root string, accounts *identity.Store) error {
	directory := filepath.Join(root, "identity", "credentials")
	if _, err := os.Lstat(directory); os.IsNotExist(err) {
		if _, err := accounts.VerifyCredentials(ctx, nil); err != nil {
			return err
		}
		if err := os.Mkdir(directory, 0700); err != nil {
			return err
		}
		_, err = secrets.Initialize(directory)
		return err
	} else if err != nil {
		return err
	}
	// An interrupted explicit upgrade may have created the empty directory.
	// Generate only when no original encrypted credentials exist and the key
	// file is absent; an unreadable or malformed existing key is never replaced.
	if _, err := os.Lstat(filepath.Join(directory, "secret.key")); os.IsNotExist(err) {
		if _, err := accounts.VerifyCredentials(ctx, nil); err != nil {
			return err
		}
		_, err = secrets.Initialize(directory)
		return err
	} else if err != nil {
		return err
	}
	cipher, err := secrets.Load(directory)
	if err != nil {
		return err
	}
	_, err = accounts.VerifyCredentials(ctx, cipher)
	return err
}
func importIdentity(ctx context.Context, root, source, sourceSHA, sourceKey string) (identity.SourceImportReceipt, error) {
	var receipt identity.SourceImportReceipt
	stored, err := ownedRoot(root)
	if err != nil {
		return receipt, err
	}
	root = stored.Path
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return receipt, err
	}
	defer lock.Close()
	accounts, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		return receipt, err
	}
	defer accounts.Close()
	profiles, err := tenants.New(root)
	if err != nil {
		return receipt, err
	}
	defer profiles.Close()
	completed, err := accounts.CheckImportDestination(ctx, sourceSHA)
	if err != nil {
		return receipt, err
	}
	credentialRoot := filepath.Join(root, "identity", "credentials")
	var cipher *secrets.Cipher
	var key []byte
	if completed {
		cipher, err = secrets.Load(credentialRoot)
		if err != nil {
			return receipt, err
		}
	} else {
		bootstrap, err := accounts.LocalOwner(ctx)
		if err != nil {
			return receipt, err
		}
		if err := profiles.RequireUnused(ctx, bootstrap); err != nil {
			return receipt, err
		}
		if sourceKey != "" {
			key, err = privatefile.Read(sourceKey, 128)
			if err != nil {
				return receipt, fmt.Errorf("原始身份凭据密钥不可用")
			}
			cipher, err = secrets.DecodeKey(string(key))
			if err != nil {
				return receipt, err
			}
		}
	}
	if _, err := identity.VerifySourceCredentials(ctx, source, sourceSHA, cipher); err != nil {
		return receipt, err
	}
	if err := profiles.BeginSourceImport(ctx, sourceSHA); err != nil {
		return receipt, err
	}
	if !completed && key != nil {
		if err := privatefile.Write(filepath.Join(credentialRoot, "secret.key"), key); err != nil {
			return receipt, err
		}
	}
	return accounts.ImportSourceSnapshot(ctx, source, sourceSHA, func(ctx context.Context, a identity.Account) error {
		return profiles.PrepareMigration(ctx, a, sourceSHA)
	})
}

type serveOptions struct {
	WebRoot                 string
	DevelopmentLocalSession bool
	SourceVisual            bool
}

func serve(ctx context.Context, root string, port int, options ...serveOptions) error {
	var config serveOptions
	if len(options) > 0 {
		config = options[0]
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stored, err := ownedRoot(root)
	if err != nil {
		return err
	}
	root = stored.Path
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if !config.SourceVisual {
		if err := tenants.CheckSourceImportGate(root); err != nil {
			return err
		}
	}
	accounts, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		return err
	}
	defer accounts.Close()
	imports, err := accounts.SourceImportDigests(ctx)
	if err != nil {
		return err
	}
	if len(imports) != 0 && !config.SourceVisual {
		return fault.New(409, "source_import_pending", "身份已迁入但完整账号发布证明缺失；不能启动业务服务")
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	var visualScope *tenants.SourceVisualScope
	if config.SourceVisual {
		if config.DevelopmentLocalSession {
			return fmt.Errorf("原账号视觉启动不能使用合成开发身份")
		}
		visualScope, err = tenants.OpenSourceVisualScope(ctx, root, stored.Record.Instance, origin, accounts)
		if err != nil {
			return fmt.Errorf("迁入账号运行范围: %w", err)
		}
		defer visualScope.Close()
		fmt.Fprintln(os.Stderr, "Core 启动：迁入范围已验证")
	}
	agents, err := codeagents.Open(root, stored.Record.Instance, codeagents.ProcessProbe{Python: os.Getenv("FPL_AGENT_ENGINE_PYTHON"), Script: os.Getenv("FPL_AGENT_ENGINE_SCRIPT"), ToolDirectory: os.Getenv("FPL_AGENT_ENGINE_TOOL_DIRECTORY")})
	if err != nil {
		return err
	}
	peerCipher, err := secrets.Load(filepath.Join(root, "identity", "peers"))
	if err != nil {
		return err
	}
	credentialCipher, err := secrets.Load(filepath.Join(root, "identity", "credentials"))
	if err != nil {
		return err
	}
	if _, err := accounts.VerifyCredentials(ctx, credentialCipher); err != nil {
		return err
	}
	managementKeys := &identity.Keys{Store: accounts, Cipher: credentialCipher}
	profiles, err := tenants.New(root)
	if err != nil {
		return err
	}
	defer profiles.Close()
	if visualScope != nil {
		if err := profiles.UseSourceVisualScope(visualScope); err != nil {
			return err
		}
	}
	profiles.AuthorizeCredential = accounts.ModelTaskAuthorizer(managementKeys.AuthorizeTask)
	profiles.Authorize = func(ctx context.Context, accountID, application string) error {
		if visualScope != nil {
			if err := visualScope.AdmitApplication(ctx, accountID, application); err != nil {
				return err
			}
		}
		account, err := accounts.Account(ctx, accountID)
		if err != nil {
			return err
		}
		if account.MustChangePassword {
			return fault.New(403, "password_change_required", "请先修改密码")
		}
		if application != "core" {
			if identity.IsBridgeScope(application) {
				return accounts.AuthorizeBridgeScope(ctx, accountID, application)
			}
			allowed, err := accounts.HasGrant(ctx, accountID, application)
			if err != nil {
				return err
			}
			if !allowed {
				return fault.New(403, "forbidden", "应用授权已撤销")
			}
		}
		return nil
	}
	allAccounts, err := accounts.Accounts(ctx)
	if err != nil {
		return err
	}
	for _, account := range allAccounts {
		if account.Active && (visualScope == nil || account.ID == visualScope.AccountID()) {
			if _, err := profiles.Open(ctx, account); err != nil {
				return fmt.Errorf("账号运行数据未就绪: %w", err)
			}
		}
	}
	fmt.Fprintln(os.Stderr, "Core 启动：账号存储已打开")
	mux := http.NewServeMux()
	identityAPI := httpapi.Identity{Store: accounts, Keys: managementKeys, Invitations: &identity.Invitations{Store: accounts, Cipher: credentialCipher}, Origin: origin, Peers: &peer.Issuer{Accounts: accounts, Cipher: peerCipher}, PrepareAccount: profiles.Prepare, CancelAccount: profiles.Revoke}
	identityAPI.LocalDesktop, err = loadLocalDesktop(ctx, stored, accounts, origin, visualScope)
	if err != nil {
		return err
	}
	identityAPI.Setup = &identity.Setup{Store: accounts, Cipher: credentialCipher, Origin: origin}
	identityAPI.BootstrapUnused = profiles.RequireUnused
	identityAPI.BootstrapPrepare = profiles.PrepareFirstAdmin
	identityAPI.AllowLocalSession = config.DevelopmentLocalSession
	identityAPI.Install(mux)
	turns := assistantturn.NewRuntime(agents)
	defer turns.Close()
	actions := assistantaction.New()
	defer actions.Close()
	stopDelivery := runActionDelivery(ctx, actions, 500*time.Millisecond)
	defer stopDelivery()
	pendingOutcomes := func() int { return profiles.PendingOutcomes() + actions.PendingOutcomes() }
	var admitRPC func(context.Context, string, string, string) error
	if visualScope != nil {
		admitRPC = visualScope.AdmitRPC
		httpapi.InstallSourceVisualPublication(mux, identityAPI, visualScope)
		(httpapi.SourceOriginals{Identity: identityAPI, Service: visualScope.OriginalService()}).Install(mux)
	}
	bridges := (httpapi.Business{Identity: identityAPI, Tenants: profiles, Agents: agents, Turns: turns, Actions: actions, AdmitRPC: admitRPC, SourceVisual: visualScope}).Install(mux)
	fmt.Fprintln(os.Stderr, "Core 启动：公共接口已装配")
	defer bridges.Close()
	if config.WebRoot != "" {
		web, err := apphost.WebHandler(config.WebRoot)
		if err != nil {
			return err
		}
		mux.Handle("/", web)
	}
	for _, path := range []string{"GET /ready", "GET /health"} {
		mux.HandleFunc(path, coreHealth(stored.Record.Instance, pendingOutcomes, profiles.Stopping))
	}
	control, err := daemon.Publish(root, origin, daemon.Identity{Service: "fpl-core", Instance: stored.Record.Instance}, version, func(context.Context) error {
		if profiles.Stopping() || pendingOutcomes() > 0 {
			return fault.New(409, "core_not_ready", "Core 正在退出或等待回执")
		}
		return nil
	})
	if err != nil {
		return err
	}
	defer control.Close()
	hooks := daemon.Hooks{Stop: cancel, PrepareStop: func(ctx context.Context, _ string) error {
		if err := actions.Flush(ctx); err != nil {
			return err
		}
		all, err := accounts.Accounts(ctx)
		if err != nil {
			return err
		}
		if visualScope != nil {
			filtered := all[:0]
			for _, account := range all {
				if account.ID == visualScope.AccountID() {
					filtered = append(filtered, account)
				}
			}
			all = filtered
		}
		return profiles.PrepareStopForAccounts(ctx, all)
	}, Resume: func(context.Context) error { return nil }}
	fmt.Println("FPL Core Go:", origin)
	var businessHandler http.Handler = mux
	if visualScope != nil {
		businessHandler = httpapi.SourceVisualBoundary(visualScope, mux)
	}
	serveErr := lifecycle.Serve(ctx, listener, httpapi.Boundary(origin, control.Handler(businessHandler, hooks)))
	// Keep all account stores alive until child effects have observed and
	// locally delivered their cancellation/confirmation. Deferred cleanup alone
	// would run after the explicit profile close in this return expression.
	bridges.Close()
	actionErr := actions.Close()
	turnErr := turns.Close()
	stopDelivery()
	return errors.Join(serveErr, actionErr, turnErr, profiles.Close())
}

func coreHealth(instance string, pendingOutcomes func() int, stopping ...func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pending := pendingOutcomes()
		paused := false
		for _, check := range stopping {
			if check() {
				paused = true
			}
		}
		code, status := 200, "ready"
		if pending > 0 || paused {
			code, status = 503, "not_ready"
		}
		jsonio.Write(w, code, map[string]any{"status": status, "application": "dsh-core", "ready": pending == 0 && !paused, "pending_outcomes": pending, "stopping": paused, "service": "fpl-core", "runtime": "go", "version": version, "instance": instance, "development": true})
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法: fpl-core init|upgrade|import-identity|bootstrap-link|serve-source-authorization|serve|start|status|stop|resume --data-root <目录> [--port 19310]")
	}
	if args[0] == "publish-source-visual" {
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		request := fs.String("request", "", "显式视觉范围发布请求")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *request == "" || fs.NArg() != 0 {
			return fmt.Errorf("需要明确的视觉范围发布请求")
		}
		result, err := tenants.PublishSourceVisualFile(ctx, *request)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(result)
		if err == nil {
			fmt.Println(string(raw))
		}
		return err
	}
	if args[0] == "publish-source-application" {
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		request := fs.String("request", "", "显式应用范围发布请求")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *request == "" || fs.NArg() != 0 {
			return fmt.Errorf("需要明确的应用范围发布请求")
		}
		result, err := tenants.PublishSourceApplicationFile(ctx, *request)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(result)
		if err == nil {
			fmt.Println(string(raw))
		}
		return err
	}
	if args[0] == "configure-local-desktop" {
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		request := fs.String("request", "", "显式本机原身份配置请求")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *request == "" || fs.NArg() != 0 {
			return fmt.Errorf("需要明确的本机配置请求")
		}
		return configureLocalDesktop(ctx, *request)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	root := fs.String("data-root", "", "显式数据目录")
	port := fs.Int("port", 19310, "本机监听端口")
	web := fs.String("web-root", "", "已构建Core看板目录，用于serve/start或迁入安装授权")
	sourceVisual := fs.Bool("source-visual", false, "使用已核验的原账号视觉范围；保留完整账号迁入屏障")
	developmentLocal := fs.Bool("development-local-session", false, "仅合成开发验收允许本机虚拟账号会话，正式安装不启用")
	source := fs.String("source-database", "", "显式冻结身份快照")
	sourceSHA := fs.String("source-sha256", "", "冻结身份快照 SHA-256")
	sourceKey := fs.String("source-secrets-key-file", "", "原始身份凭据密钥文件；不在命令行传入密钥值")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *root == "" || fs.NArg() != 0 {
		return fmt.Errorf("必须明确指定 --data-root，不能使用额外位置参数")
	}
	if *port < 0 || *port > 65535 {
		return fmt.Errorf("无效端口")
	}
	if args[0] != "import-identity" && (*source != "" || *sourceSHA != "" || *sourceKey != "") {
		return fmt.Errorf("来源参数只用于显式身份迁入")
	}
	if *web != "" && args[0] != "serve" && args[0] != "start" && args[0] != "serve-source-authorization" {
		return fmt.Errorf("页面目录只用于serve/start或serve-source-authorization")
	}
	var invalidFlag string
	fs.Visit(func(f *flag.Flag) {
		if (f.Name == "development-local-session" || f.Name == "source-visual") && args[0] != "serve" && args[0] != "start" {
			invalidFlag = f.Name
		}
	})
	if invalidFlag != "" {
		return fmt.Errorf("开发会话开关仅用于显式serve/start")
	}
	absolute, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	switch args[0] {
	case "serve-source-authorization":
		return serveSourceAuthorization(ctx, absolute, *port, *web)
	case "bootstrap-link":
		return bootstrapLink(ctx, absolute)
	case "init":
		if err := initialize(ctx, absolute); err != nil {
			return err
		}
		fmt.Println("Core 数据已显式初始化")
		return nil
	case "serve":
		return serve(ctx, absolute, *port, serveOptions{WebRoot: *web, DevelopmentLocalSession: *developmentLocal, SourceVisual: *sourceVisual})
	case "start", "status", "stop", "resume":
		return controlService(ctx, args[0], absolute, *port, serveOptions{WebRoot: *web, DevelopmentLocalSession: *developmentLocal, SourceVisual: *sourceVisual})
	case "upgrade":
		if err := upgrade(ctx, absolute); err != nil {
			return err
		}
		fmt.Println("Core Go 数据模式已显式升级")
		return nil
	case "import-identity":
		if *source == "" || *sourceSHA == "" {
			return fmt.Errorf("身份迁入必须提供 --source-database 与 --source-sha256")
		}
		receipt, err := importIdentity(ctx, absolute, *source, *sourceSHA, *sourceKey)
		if err != nil {
			return err
		}
		data, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	default:
		return fmt.Errorf("未知操作 %q", args[0])
	}
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
