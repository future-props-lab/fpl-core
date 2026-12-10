package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"os"
	"path/filepath"
)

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
