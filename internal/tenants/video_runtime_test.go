package tenants

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

func TestVideoStagingRequiresExplicitUpgradeAndNeverAdoptsUnknownOriginals(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"identity", "accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := identity.Initialize(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer ids.Close()
	owner, err := ids.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = InitializeProfile(ctx, root, owner.ID); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.RequireUnused(ctx, owner); err != nil {
		t.Fatal(err)
	}
	// Model a prior Go profile without this component, using only its empty
	// initialized directory. The normal Open must not silently manufacture it.
	path := filepath.Join(root, "video-results")
	if err = os.Rename(path, path+"-saved"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Open(ctx, owner); err == nil {
		t.Fatal("missing staging silently initialized")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("Open manufactured staging")
	}
	if err = m.Upgrade(ctx, owner); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(path, "unassigned-original.bin")
	if err = os.WriteFile(unknown, []byte("sole unknown original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.RequireUnused(ctx, owner); err == nil {
		t.Fatal("nonempty staging adopted as unused")
	}
	if raw, err := os.ReadFile(unknown); err != nil || string(raw) != "sole unknown original" {
		t.Fatal("unknown original removed", err)
	}
	if err = os.Remove(unknown); err != nil {
		t.Fatal(err)
	}
	tenant, err := m.Open(ctx, owner)
	if err != nil || tenant.VideoResults == nil {
		t.Fatal("explicit upgrade did not publish usable staging", err)
	}
}
