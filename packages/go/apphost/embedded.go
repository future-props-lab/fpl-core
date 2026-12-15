package apphost

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// EmbeddedConfig names a Core capability store owned by this application.
// Opening it must not listen on a port or manufacture missing identity/history.
type EmbeddedConfig struct{ Root, ApplicationID, Origin string }
type EmbeddedRuntime struct {
	Federated *FederatedLogin
	Core      *client.Client
	Identity  http.Handler
	Close     func() error
}
type EmbeddedProvider interface {
	Initialize(context.Context, EmbeddedConfig) (protocol.InstallationGrant, error)
	Open(context.Context, EmbeddedConfig) (*EmbeddedRuntime, error)
}

func (d Definition) initializeEmbedded(ctx context.Context, root string) error {
	if d.Embedded == nil {
		return fmt.Errorf("应用未装配嵌入式 Core")
	}
	if _, err := os.Lstat(root); err == nil {
		return fmt.Errorf("初始化目标已存在；请显式迁入原工作空间")
	} else if !os.IsNotExist(err) {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(root), ".fpl-embedded-init-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	stage, err = filepath.EvalSymlinks(stage)
	if err != nil {
		return err
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", d.Port)
	grant, err := d.Embedded.Initialize(ctx, EmbeddedConfig{Root: filepath.Join(stage, "core"), ApplicationID: d.ApplicationID, Origin: origin})
	if err != nil {
		return err
	}
	if grant.Client == nil || grant.Client.ID != d.ApplicationID || grant.AccountID == "" || grant.ApplicationOrigin != origin || grant.Origin != origin {
		return fmt.Errorf("嵌入式本机身份回执不一致")
	}
	config := IdentityConfig{Origin: grant.Origin, ID: grant.Client.ID, Token: grant.Client.Token}
	binding := &installationRecord{Schema: 1, CoreOrigin: grant.Origin, InstallationBinding: protocol.InstallationBinding{ApplicationID: d.ApplicationID, AccountID: grant.AccountID, ApplicationOrigin: origin, BridgeID: grant.Bridge.ID}}
	app := filepath.Join(filepath.Dir(root), ".fpl-embedded-app-"+rand.Text())
	defer os.RemoveAll(app)
	if err := d.initializeConfig(ctx, app, config, binding); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(stage, "core"), filepath.Join(app, "core")); err != nil {
		return err
	}
	owner, err := d.ownedForMaintenance(app)
	if err != nil {
		return err
	}
	owner.Embedded = true
	if err := privatefile.JSON(filepath.Join(app, "go-owner.json"), owner); err != nil {
		return err
	}
	entry := desktopEntryRecord{1, owner.Instance, d.ApplicationID, grant.AccountID, grant.Origin, origin, grant.Bridge.Token}
	if err := privatefile.JSON(filepath.Join(app, "desktop-entry.json"), entry); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return privatefile.PublishDirectory(app, root)
}

// CoreMode is also used by launchers without reading credentials.
func CoreMode(root string) (string, error) {
	raw, err := privatefile.Read(filepath.Join(root, "go-owner.json"), 4096)
	var owner serviceOwner
	if err != nil {
		return "", err
	}
	if json.Unmarshal(raw, &owner) != nil || owner.Schema != 1 || owner.Runtime != "go" || owner.Application == "" {
		return "", fmt.Errorf("应用归属不可核验")
	}
	if owner.Embedded {
		return "embedded", nil
	}
	return "", fmt.Errorf("应用尚未迁入进程内 Core")
}

// InitializeAccountTransferRoot is an explicit maintenance initializer for a
// fresh target. The caller must verify the selected legacy source independently.
func (d Definition) InitializeAccountTransferRoot(ctx context.Context, root string) error {
	if d.ApplicationID == "" || d.Initialize == nil || d.Embedded == nil {
		return fmt.Errorf("迁移目标声明不完整")
	}
	return d.initializeEmbedded(ctx, root)
}
