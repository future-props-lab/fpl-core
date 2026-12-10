package tenants

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestFirstAdminReusesLiveEmptyStoreAndRecoversReservedProfile(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	for _, dir := range []string{"identity", "accounts", "provisioning"} {
		os.Mkdir(filepath.Join(root, dir), 0700)
	}
	accounts, err := identity.Initialize(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer accounts.Close()
	original, err := accounts.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = InitializeProfile(ctx, root, original.ID); err != nil {
		t.Fatal(err)
	}
	manager, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	old, err := manager.Open(ctx, original)
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.RequireUnused(ctx, original); err != nil {
		t.Fatal("live store opened its own lifetime lock twice", err)
	}
	proof, _, err := accounts.FirstAdminProof(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	q := identity.FirstAdminRequest{Token: proof, Username: "initial-admin", Password: "synthetic-initial-password"}
	var reserved string
	if _, err = accounts.BootstrapFirstAdmin(ctx, q, "test", manager.RequireUnused, func(ctx context.Context, a protocol.Account) error {
		reserved = a.ID
		if err := manager.PrepareFirstAdmin(ctx, a); err != nil {
			return err
		}
		return errors.New("synthetic interrupted identity commit")
	}); err == nil {
		t.Fatal("interrupted prepare committed identity")
	}
	created, err := accounts.BootstrapFirstAdmin(ctx, q, "test", manager.RequireUnused, func(ctx context.Context, a protocol.Account) error {
		if a.ID != reserved || a.ID == original.ID {
			t.Fatal("recovery changed reserved account or adopted placeholder")
		}
		return manager.PrepareFirstAdmin(ctx, a)
	})
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := manager.Open(ctx, created.Account)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tenant.Store.SaveConfig(ctx, "new-account-proof", json.RawMessage(`{"value":"persisted"}`), 0); err != nil {
		t.Fatal(err)
	}
	if err = old.Store.RequireEmpty(ctx); err != nil {
		t.Fatal("old initialization profile was adopted or modified", err)
	}
	if err = manager.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	tenant, err = reopened.Open(ctx, created.Account)
	if err != nil {
		t.Fatal(err)
	}
	value, err := tenant.Store.Config(ctx, "new-account-proof", json.RawMessage(`null`))
	if err != nil || string(value.Value) != `{"value":"persisted"}` {
		t.Fatal("account directory changed across restart", err)
	}
}
func TestFirstAdminProfileRecoveryDoesNotAdoptForeignIntentOrBusiness(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	os.Mkdir(filepath.Join(root, "accounts"), 0700)
	os.Mkdir(filepath.Join(root, "provisioning"), 0700)
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	foreign := protocol.Account{ID: "already-prepared-account", Role: "admin", Active: true}
	if err = m.Prepare(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareFirstAdmin(ctx, foreign); err == nil {
		t.Fatal("normal prepared account became first-admin profile")
	}
	a := protocol.Account{ID: "reserved-first-admin", Role: "admin", Active: true}
	if err = m.PrepareFirstAdmin(ctx, a); err != nil {
		t.Fatal(err)
	}
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tenant.Store.SaveConfig(ctx, "keep-private", json.RawMessage(`{"keep":true}`), 0); err != nil {
		t.Fatal(err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.PrepareFirstAdmin(ctx, a); err == nil {
		t.Fatal("prepared business profile adopted as empty")
	}
	tenant, err = reopened.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	value, err := tenant.Store.Config(ctx, "keep-private", json.RawMessage(`null`))
	if err != nil || string(value.Value) != `{"keep":true}` {
		t.Fatal("private content changed", err)
	}
}
