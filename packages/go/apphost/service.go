package apphost

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type IdentityConfig struct {
	Origin       string            `json:"origin"`
	ID           string            `json:"id"`
	Token        string            `json:"token"`
	OwnerAliases map[string]string `json:"owner_aliases,omitempty"`
}
type serviceOwner struct {
	Schema      int    `json:"schema_version"`
	Application string `json:"application_id"`
	Runtime     string `json:"runtime"`
	Instance    string `json:"instance"`
	Editors     bool   `json:"editor_barrier,omitempty"`
	Bound       bool   `json:"installation_bound,omitempty"`
	Embedded    bool   `json:"embedded_core,omitempty"`
}
type accessRecord struct {
	Schema        int    `json:"schema_version"`
	SessionSecret string `json:"session_secret"`
}
type Runtime struct {
	Root    string
	Origin  string
	Core    *client.Client
	Peers   *PeerRoutes
	Editors *EditorBarrier
	Jobs    *BackgroundJobs
}
type Definition struct {
	ApplicationID string
	DisplayName   string
	HomePath      string
	Version       string
	Port          int
	Editors       bool
	Embedded      EmbeddedProvider
	Initialize    func(context.Context, string) error
	// Upgrade is explicit stopped maintenance. It owns its lifecycle lock and
	// must not initialize missing stores or run as part of serve.
	Upgrade func(context.Context, string) error
	// Open must check every required store and never initialize missing business data.
	Open func(context.Context, Runtime) (http.Handler, func() error, error)
}

func readIdentity(path, application string) (IdentityConfig, error) {
	var value IdentityConfig
	data, err := privatefile.Read(path, 16384)
	if err != nil {
		return value, fmt.Errorf("应用与 Core 的原始配对配置不可用")
	}
	if err := json.Unmarshal(data, &value); err != nil || value.ID != application {
		return value, fmt.Errorf("Core 配对配置不属于本应用")
	}
	c, err := client.New(value.Origin, value.ID, value.Token)
	if err != nil {
		return value, err
	}
	c.CloseIdleConnections()
	return value, nil
}
func (d Definition) initializeConfig(ctx context.Context, root string, identity IdentityConfig, binding *installationRecord, checks ...func(context.Context) error) error {
	if _, err := os.Lstat(root); err == nil {
		return fmt.Errorf("初始化目标已存在，禁止覆盖")
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(root)
	stage, err := os.MkdirTemp(parent, ".fpl-app-init-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	stage, err = filepath.EvalSymlinks(stage)
	if err != nil {
		return err
	}
	secret := make([]byte, 48)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	if err := privatefile.JSON(filepath.Join(stage, "go-access.json"), accessRecord{1, base64.RawURLEncoding.EncodeToString(secret)}); err != nil {
		return err
	}
	if err := privatefile.JSON(filepath.Join(stage, "identity.json"), identity); err != nil {
		return err
	}
	if binding != nil {
		if err := privatefile.JSON(filepath.Join(stage, "go-installation.json"), binding); err != nil {
			return err
		}
	}
	if err := d.Initialize(ctx, stage); err != nil {
		return err
	}
	if d.Editors {
		if err := initializeEditors(stage); err != nil {
			return err
		}
	}
	if err := privatefile.JSON(filepath.Join(stage, "go-owner.json"), serviceOwner{Schema: 1, Application: d.ApplicationID, Runtime: "go", Instance: rand.Text(), Editors: d.Editors, Bound: binding != nil}); err != nil {
		return err
	}
	for _, check := range checks {
		if err := check(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Lstat(root); err == nil {
		return fmt.Errorf("初始化目标已由另一操作创建")
	} else if !os.IsNotExist(err) {
		return err
	}
	return privatefile.PublishDirectory(stage, root)
}

type serviceOptions struct {
	DesktopEntry bool
	Discard      bool
}

func (d Definition) serve(ctx context.Context, root, webRoot string, port int, options ...serviceOptions) (result error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, err := privatefile.CheckRoot(root); err != nil {
		return err
	}
	if err := checkEmbeddedSwitch(root); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(root, ".storage-paused")); err == nil {
		return fmt.Errorf("应用存储仍处于停写状态")
	} else if !os.IsNotExist(err) {
		return err
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	var owner serviceOwner
	raw, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
	if err != nil {
		return fmt.Errorf("Go 应用存储归属记录不可用")
	}
	if err := json.Unmarshal(raw, &owner); err != nil || owner.Schema != 1 || owner.Application != d.ApplicationID || owner.Runtime != "go" || owner.Instance == "" {
		return fmt.Errorf("应用存储归属或版本不匹配")
	}
	if err := CheckBusinessUpgrade(root); err != nil {
		return err
	}
	if !owner.Embedded || d.Embedded == nil {
		return fmt.Errorf("应用必须使用自己的进程内 Core；请显式迁入已有数据后启动")
	}
	identity, err := readIdentity(filepath.Join(root, "identity.json"), d.ApplicationID)
	if err != nil {
		return err
	}
	var access accessRecord
	raw, err = privatefile.Read(filepath.Join(root, "go-access.json"), 4096)
	if err != nil {
		return fmt.Errorf("原应用会话密钥不可用；没有生成替代密钥")
	}
	if err := json.Unmarshal(raw, &access); err != nil || access.Schema != 1 || len(access.SessionSecret) < 32 {
		return fmt.Errorf("原应用会话密钥不可用")
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	local, err := d.Embedded.Open(ctx, EmbeddedConfig{Root: filepath.Join(root, "core"), ApplicationID: d.ApplicationID, Origin: origin})
	if err != nil {
		return err
	}
	if local == nil || local.Core == nil || local.Identity == nil || local.Close == nil {
		return fmt.Errorf("嵌入式 Core 入口不完整")
	}
	defer func() { result = errors.Join(result, local.Close()) }()
	core := local.Core
	defer core.CloseIdleConnections()
	if err := checkSourcePublication(ctx, root, core); err != nil {
		return err
	}
	if owner.Bound {
		binding, err := readInstallation(root)
		if err != nil {
			return err
		}
		if binding.ApplicationID != d.ApplicationID || binding.ApplicationOrigin != origin || binding.CoreOrigin != identity.Origin {
			return fmt.Errorf("当前监听地址或Core配置与原安装绑定不一致")
		}
	}
	peers := NewPeerRoutes(root)
	plug, err := NewPluginAccess(root, d.ApplicationID, origin)
	if err != nil {
		return err
	}
	var editors *EditorBarrier
	if d.Editors {
		editors, err = openEditors(root, core.CoordinateApplication)
		if err != nil {
			return err
		}
	}
	var desktop *DesktopLogin
	desktop, err = d.desktopLogin(root, owner, origin, core)
	if err != nil {
		return err
	}
	host, err := New(Config{Origin: origin, CoreOrigin: identity.Origin, Core: core, SessionSecret: []byte(access.SessionSecret), OwnerAliases: identity.OwnerAliases, PeerRoutes: peers, Plugin: plug, Editors: editors, Desktop: desktop})
	if err != nil {
		return err
	}
	host.federated = local.Federated
	api, closeBusiness, err := d.Open(ctx, Runtime{Root: root, Origin: origin, Core: core, Peers: peers, Editors: editors, Jobs: host.BackgroundJobs()})
	if err != nil {
		return err
	}
	if closeBusiness != nil {
		defer func() { result = errors.Join(result, closeBusiness()) }()
	}
	if api == nil {
		return fmt.Errorf("应用业务入口不可用")
	}
	if editors != nil {
		if err := editors.recoverForcedStop(ctx, root, daemon.Identity{Service: d.ApplicationID, Instance: owner.Instance}); err != nil {
			return err
		}
		if err := editors.resumeCompleted(ctx); err != nil {
			return err
		}
	}
	mux := http.NewServeMux()
	capabilities := []string{"dsh-plugin-pairing", "embedded-core"}
	if d.Editors {
		capabilities = append(capabilities, "editor-save-barrier")
	}
	for _, path := range []string{"GET /ready", "GET /health"} {
		mux.HandleFunc(path, applicationHealth(d.ApplicationID, d.Version, owner.Instance, func(ctx context.Context) error { _, err := core.Health(ctx); return err }, capabilities...))
	}
	application, err := applicationWebHandler(webRoot, api)
	if err != nil {
		return err
	}
	mux.Handle("/", application)

	fmt.Println("FPL Go application:", origin)
	control, err := daemon.Publish(root, origin, daemon.Identity{Service: d.ApplicationID, Instance: owner.Instance}, d.Version, func(ctx context.Context) error {
		if editors != nil && !editors.Ready() {
			return fault.New(409, "application_paused", "应用保存屏障尚未恢复")
		}
		_, err := core.Health(ctx)
		return err
	})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, control.Close()) }()
	hooks := daemon.Hooks{Stop: cancel, PrepareStop: func(ctx context.Context, operation string) error {
		if editors == nil {
			return fault.New(503, "editor_barrier_unavailable", "此应用尚未接入安全停止屏障")
		}
		return editors.PrepareStop(ctx, operation)
	}, DiscardSaves: func(ctx context.Context, operation string) error {
		if editors == nil {
			return fault.New(503, "editor_barrier_unavailable", "此应用尚未接入安全停止屏障")
		}
		return editors.DiscardSaves(ctx, operation)
	}, Resume: func(ctx context.Context) error {
		if editors == nil {
			return fault.New(503, "editor_barrier_unavailable", "此应用尚未接入保存屏障")
		}
		return editors.Resume(ctx)
	}}
	var applicationHandler http.Handler = host.Handler(mux)
	if local != nil && local.Identity != nil {
		next := applicationHandler
		applicationHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/v1/identity/") {
				local.Identity.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	guarded, err := httpguard.Boundary(origin, control.Handler(applicationHandler, hooks))
	if err != nil {
		return err
	}
	// Source adapters opt into owner supervision; normal desktop and plugin
	// runtimes retain their independent service lifetime.
	if raw := os.Getenv("FPL_DEVELOPMENT_CONTROLLER_PID"); raw != "" {
		pid, parseErr := strconv.Atoi(raw)
		if parseErr != nil || pid <= 1 || pid == os.Getpid() {
			return fmt.Errorf("开发控制器 PID 无效")
		}
		go control.WatchOwner(ctx, pid, hooks, func(err error) { fmt.Fprintln(os.Stderr, err) })
	}
	return lifecycle.Serve(ctx, listener, guarded)
}

func applicationHealth(application, version, instance string, check func(context.Context) error, capabilities ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		probe, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err := check(probe)
		code, status := 200, "ready"
		if err != nil {
			code, status = 503, "not_ready"
		}
		available := []string{}
		if err == nil {
			available = append(available, capabilities...)
		}
		jsonio.Write(w, code, map[string]any{"status": status, "application": application, "ready": err == nil, "core_connected": err == nil, "service": application, "runtime": "go", "version": version, "instance": instance, "capabilities": available})
	}
}
func staticHandler(root string) (http.Handler, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, err
	}
	index := filepath.Join(canonical, "index.html")
	info, err := os.Lstat(index)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("已打包页面不可用")
	}
	files := http.FileServer(http.Dir(canonical))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			w.WriteHeader(405)
			return
		}
		candidate := filepath.Join(canonical, filepath.FromSlash(r.URL.Path))
		if rel, err := filepath.Rel(canonical, candidate); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			http.NotFound(w, r)
			return
		}
		if info, err := os.Lstat(candidate); err == nil && info.Mode().IsRegular() {
			resolved, err := filepath.EvalSymlinks(candidate)
			if err == nil && resolved == candidate {
				files.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFile(w, r, index)
	}), nil
}

// Run supplies the shared native CLI; application code provides its own stores and routes.
func Run(ctx context.Context, args []string, d Definition) error {
	if d.ApplicationID == "" || d.Initialize == nil || d.Open == nil {
		return fmt.Errorf("应用声明不完整")
	}
	if len(args) < 1 {
		return fmt.Errorf("用法: init|upgrade|serve|start|status|stop|resume|migrate-embedded|migrate-history --data-root <目录> [--port <端口>] [--web-root <页面目录>]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	root := fs.String("data-root", "", "显式应用数据目录")
	sourceCore := fs.String("source-core-root", "", "已发布原账号的明确 Core 来源目录，仅单进程交接使用")
	port := fs.Int("port", d.Port, "本机监听端口")
	web := fs.String("web-root", "", "已构建页面目录")
	desktop := fs.Bool("desktop-entry", false, "显式本机桌面入口，须有原账号绑定")
	discard := fs.Bool("discard", false, "明确放弃未确认的编辑保存并停止，仅用于 stop")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *root == "" || fs.NArg() != 0 || *port < 0 || *port > 65535 {
		return fmt.Errorf("需要明确的数据目录和有效端口，不能包含额外位置参数")
	}
	allowed := map[string]map[string]bool{
		"migrate-history":  {"data-root": true, "source-core-root": true, "port": true},
		"migrate-embedded": {"data-root": true, "source-core-root": true, "port": true},
		"init":             {"data-root": true, "port": true}, "upgrade": {"data-root": true}, "status": {"data-root": true}, "stop": {"data-root": true, "discard": true}, "resume": {"data-root": true},
		"start": {"data-root": true, "port": true, "web-root": true, "desktop-entry": true}, "serve": {"data-root": true, "port": true, "web-root": true, "desktop-entry": true},
	}
	var invalidFlag string
	fs.Visit(func(f *flag.Flag) {
		if !allowed[args[0]][f.Name] {
			invalidFlag = f.Name
		}
	})
	if invalidFlag != "" {
		return fmt.Errorf("参数 --%s 不用于此操作", invalidFlag)
	}
	absolute, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	switch args[0] {
	case "migrate-history":
		return d.MigratePublicHistory(ctx, absolute, *sourceCore, *port)
	case "migrate-embedded":
		return d.MigrateEmbedded(ctx, absolute, *sourceCore, *port)
	case "init":
		d.Port = *port
		return d.initializeEmbedded(ctx, absolute)
	case "serve":
		return d.serve(ctx, absolute, *web, *port, serviceOptions{DesktopEntry: *desktop})
	case "upgrade":
		if d.Upgrade != nil {
			if err := d.Upgrade(ctx, absolute); err != nil {
				return err
			}
		}
		return d.upgrade(ctx, absolute)
	case "start", "status", "stop", "resume":
		return d.control(ctx, args[0], absolute, *web, *port, serviceOptions{DesktopEntry: *desktop, Discard: *discard})
	default:
		return fmt.Errorf("未知应用操作")
	}
}
