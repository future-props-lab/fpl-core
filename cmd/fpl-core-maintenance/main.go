// fpl-core-maintenance handles explicit stopped source-data migration only.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

type owner struct {
	Schema   int    `json:"schema_version"`
	Service  string `json:"service"`
	Runtime  string `json:"runtime"`
	Instance string `json:"instance"`
	Agents   bool   `json:"agent_runtime,omitempty"`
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

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法: fpl-core-maintenance upgrade|import-identity|serve-source-authorization|publish-source-visual|publish-source-application|configure-source-desktop")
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
	if args[0] == "configure-source-desktop" {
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
	root := fs.String("data-root", "", "明确的离线来源目录")
	port := fs.Int("port", 19310, "仅迁入授权工具监听端口")
	web := fs.String("web-root", "", "迁入授权页面目录")
	source := fs.String("source-database", "", "冻结身份快照")
	sha := fs.String("source-sha256", "", "冻结快照摘要")
	key := fs.String("source-secrets-key-file", "", "来源凭据密钥文件")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *root == "" || fs.NArg() != 0 || *port < 0 || *port > 65535 {
		return fmt.Errorf("需要明确的数据目录和有效端口")
	}
	allowed := map[string]map[string]bool{"upgrade": {"data-root": true}, "import-identity": {"data-root": true, "source-database": true, "source-sha256": true, "source-secrets-key-file": true}, "serve-source-authorization": {"data-root": true, "port": true, "web-root": true}}
	invalid := ""
	fs.Visit(func(f *flag.Flag) {
		if !allowed[args[0]][f.Name] {
			invalid = f.Name
		}
	})
	if invalid != "" {
		return fmt.Errorf("参数 --%s 不用于此操作", invalid)
	}
	absolute, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	switch args[0] {
	case "upgrade":
		return upgrade(ctx, absolute)
	case "import-identity":
		if *source == "" || *sha == "" {
			return fmt.Errorf("必须提供冻结快照和摘要")
		}
		receipt, err := importIdentity(ctx, absolute, *source, *sha, *key)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(receipt)
		if err == nil {
			fmt.Println(string(raw))
		}
		return err
	case "serve-source-authorization":
		return serveSourceAuthorization(ctx, absolute, *port, *web)
	default:
		return fmt.Errorf("不支持的来源维护操作；Core 仅随工坊进程运行")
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
