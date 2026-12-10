package tenants

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func integrationManager(t *testing.T) (*Manager, protocol.Account) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"accounts", "provisioning"} {
		if err = os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	a := protocol.Account{ID: "synthetic-integration-account", Role: "user", Active: true}
	if err = m.Prepare(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return m, a
}

func insertIntegrationReceipt(t *testing.T, root string) {
	t.Helper()
	db, err := sqlite.Open(context.Background(), filepath.Join(root, "integrations", "integrations.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO integration_transfer_receipts(id,result,created_at) VALUES('synthetic-owned-receipt','{"preserve":true}','2026-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationAccountPreparationAndUnusedGuardIncludeReceipts(t *testing.T) {
	ctx := context.Background()
	for _, cached := range []bool{false, true} {
		t.Run(map[bool]string{false: "unopened", true: "opened"}[cached], func(t *testing.T) {
			m, a := integrationManager(t)
			if err := m.RequireUnused(ctx, a); err != nil {
				t.Fatal(err)
			}
			if cached {
				tenant, err := m.Open(ctx, a)
				if err != nil || tenant.Integrations == nil {
					t.Fatal("required integration component not opened", err)
				}
				if err = m.RequireUnused(ctx, a); err != nil {
					t.Fatal("empty live profile rejected", err)
				}
			}
			insertIntegrationReceipt(t, m.location(a))
			if err := m.RequireUnused(ctx, a); err == nil {
				t.Fatal("integration-only business receipt treated as unused")
			}
		})
	}
}

func TestIntegrationOpenRequiresExplicitUpgradeAndPreservesBusiness(t *testing.T) {
	ctx := context.Background()
	m, a := integrationManager(t)
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tenant.Store.SaveConfig(ctx, "preserved-setting", json.RawMessage(`{"keep":true}`), 0); err != nil {
		t.Fatal(err)
	}
	r, err := tenant.Assistant.Records(a.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	root := m.root
	profileRoot := m.location(a)
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	// Simulate a previous Go profile predating explicit integration preparation.
	if err = os.Rename(filepath.Join(profileRoot, "integrations"), filepath.Join(profileRoot, "preserved-integrations")); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.Open(ctx, a); err == nil {
		t.Fatal("normal Open initialized missing integration store")
	}
	if _, err = os.Lstat(filepath.Join(profileRoot, "integrations")); !os.IsNotExist(err) {
		t.Fatal("Open wrote missing integration directory", err)
	}
	if err = reopened.Upgrade(ctx, a); err != nil {
		t.Fatal(err)
	}
	tenant, err = reopened.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	value, err := tenant.Store.Config(ctx, "preserved-setting", json.RawMessage(`null`))
	if err != nil || string(value.Value) != `{"keep":true}` {
		t.Fatal("upgrade changed settings", string(value.Value), err)
	}
	r, err = tenant.Assistant.Records(a.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Detail(ctx, conversation.ID); err != nil {
		t.Fatal("upgrade lost conversation", err)
	}
	if err = reopened.Upgrade(ctx, a); err == nil {
		t.Fatal("upgrade accepted an open profile")
	}
	if err = reopened.Close(); err != nil {
		t.Fatal(err)
	}
	insertIntegrationReceipt(t, profileRoot)
	last, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer last.Close()
	if err = last.Upgrade(ctx, a); err != nil {
		t.Fatal("explicit recheck of existing original store", err)
	}
	if err = last.RequireUnused(ctx, a); err == nil {
		t.Fatal("existing records lost during upgrade")
	}
	db, err := sqlite.Open(ctx, filepath.Join(profileRoot, "integrations", "integrations.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var result string
	if err = db.QueryRow(`SELECT result FROM integration_transfer_receipts WHERE id='synthetic-owned-receipt'`).Scan(&result); err != nil || result != `{"preserve":true}` {
		t.Fatal("upgrade replaced original receipt", result, err)
	}
}

func TestIntegrationInvalidStateNeverBecomesEmptyOnOpenOrUpgrade(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"empty-directory", "symlink", "bad-ledger"} {
		t.Run(kind, func(t *testing.T) {
			m, a := integrationManager(t)
			target := filepath.Join(m.location(a), "integrations")
			if kind == "bad-ledger" {
				db, err := sqlite.Open(ctx, filepath.Join(target, "integrations.sqlite3"), false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(`UPDATE integration_migrations SET checksum='synthetic-drift'`)
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Rename(target, target+"-original"); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "symlink" {
					err = os.Symlink(target+"-original", target)
				} else {
					err = os.Mkdir(target, 0700)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := m.Open(ctx, a); err == nil {
				t.Fatal("ambiguous store accepted")
			}
			if err := m.Upgrade(ctx, a); err == nil {
				t.Fatal("upgrade adopted or repaired ambiguous store")
			}
			if kind == "empty-directory" {
				entries, err := os.ReadDir(target)
				if err != nil || len(entries) != 0 {
					t.Fatal("replacement DB created", entries, err)
				}
			}
		})
	}
}

func TestFirstAdminRecoveryRejectsIntegrationOnlyBusiness(t *testing.T) {
	ctx := context.Background()
	m, _ := integrationManager(t)
	a := protocol.Account{ID: "reserved-integration-admin", Role: "admin", Active: true}
	if err := m.PrepareFirstAdmin(ctx, a); err != nil {
		t.Fatal(err)
	}
	insertIntegrationReceipt(t, m.location(a))
	if err := m.PrepareFirstAdmin(ctx, a); err == nil {
		t.Fatal("first-admin retry adopted integration business")
	}
}
