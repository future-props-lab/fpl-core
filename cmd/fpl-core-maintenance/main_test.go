package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
)

func TestExplicitInitializationAndMissingStorage(t *testing.T) {
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "data")
	if err := run(ctx, []string{"serve", "--data-root", root}); err == nil {
		t.Fatal("missing data silently initialized")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("serve modified missing data")
	}
	if err := initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := initialize(ctx, root); err == nil {
		t.Fatal("existing data overwritten")
	}
	store, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	owner, err := store.LocalOwner(ctx)
	if err != nil || !owner.Legacy || owner.Role != "admin" {
		t.Fatal("recovery owner missing", err)
	}
	if info, err := os.Stat(filepath.Join(root, "access/secret.key")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("key permissions", err)
	}
}

func TestUpgradeRequiresExclusiveOwnedUnpausedStorage(t *testing.T) {
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "core")
	if err := initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err == nil {
		t.Fatal("upgrade bypassed active provider lock")
	}
	lock.Close()
	if err := os.WriteFile(filepath.Join(root, ".storage-paused"), []byte("synthetic freeze"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err == nil {
		t.Fatal("upgrade modified paused storage")
	}
	if err := os.Remove(filepath.Join(root, ".storage-paused")); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"serve", "--data-root", root, "--source-sha256", "not-allowed"}); err == nil {
		t.Fatal("serve accepted migration-only parameters")
	}
}

func TestExplicitUpgradeCompletesEmptyCredentialDirectoryButNeverReplacesBadKey(t *testing.T) {
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "core")
	if err := initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(root, "identity", "credentials", "secret.key")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err != nil {
		t.Fatal("empty directory could not recover", err)
	}
	if err := os.WriteFile(key, []byte("synthetic-invalid-existing-key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err == nil {
		t.Fatal("malformed original key replaced")
	}
	data, err := os.ReadFile(key)
	if err != nil || string(data) != "synthetic-invalid-existing-key" {
		t.Fatal("existing key modified", err)
	}
}

func TestUpgradeAddsAssistantOnlyThroughExplicitMaintenance(t *testing.T) {
	ctx := context.Background()
	parent, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(parent, "core")
	if err := initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	// This isolated profile models a previous Go build, never the frozen data.
	directory := filepath.Join(root, "amadeus")
	if err := os.RemoveAll(directory); err != nil {
		t.Fatal(err)
	}
	if _, err := assistant.Open(ctx, directory); err == nil {
		t.Fatal("opening silently manufactured missing assistant")
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("opening modified missing storage")
	}
	// Exercise the formerly early-returning credential recovery branch too.
	if err := os.Remove(filepath.Join(root, "identity", "credentials", "secret.key")); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	s, err := assistant.Open(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, err := s.Records("synthetic-account", "synthetic-account")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	items, err := r.List(ctx)
	if err != nil || len(items) != 1 {
		t.Fatal("upgrade lost existing assistant", items, err)
	}
}
