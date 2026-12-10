package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func sourceGateCore(t *testing.T, firstAdmin bool) (string, string) {
	t.Helper()
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "core")
	if err := initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	if !firstAdmin {
		return root, ""
	}
	accounts, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer accounts.Close()
	profiles, err := tenants.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	proof, _, err := accounts.FirstAdminProof(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	created, err := accounts.BootstrapFirstAdmin(ctx, identity.FirstAdminRequest{Token: proof, Username: "first-admin", Password: "synthetic-first-password"}, "test", profiles.RequireUnused, profiles.PrepareFirstAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = profiles.Open(ctx, created.Account); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(created.Account.ID))
	intent := filepath.Join(root, "provisioning", hex.EncodeToString(digest[:])+".json")
	// This is exactly the old ready projection after MigrationSource was lost.
	raw, err := json.Marshal(map[string]any{"schema_version": 1, "account_id": created.Account.ID, "status": "ready"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(intent, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return root, intent
}
func TestServeRefusesHistoricalImportedIdentityWithoutSourceMarker(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		root, intent := sourceGateCore(t, true)
		before, err := os.ReadFile(intent)
		if err != nil {
			t.Fatal(err)
		}
		db, err := sqlite.Open(context.Background(), filepath.Join(root, "identity", "identity.db"), false)
		if err != nil {
			t.Fatal(err)
		}
		sourceSHA := strings.Repeat("a", 64)
		counts := map[string]int64{}
		for _, table := range []string{"users", "auth_sessions", "cloud_control_factors", "cloud_control_unlocks", "identity_account_events", "identity_certification_audit_receipts", "identity_import_receipts", "identity_integration_intents", "identity_model_audit_intents", "identity_model_audit_receipts", "identity_visual_generation_approvals", "management_api_keys", "registration_invite_codes", "registration_redemptions", "security_audit_events"} {
			counts[table] = 0
		}
		counts["users"] = 1
		receipt := identity.SourceImportReceipt{Schema: 1, SourceSHA: sourceSHA, Tables: counts}
		raw, _ := json.Marshal(receipt)
		if corrupt {
			raw = []byte(`{"schema_version":1}`)
		}
		if _, err = db.Exec("INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", sourceSHA, string(raw), "2026-01-01 00:00:00"); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		// Invalid port is deliberately unreachable: the receipt must block startup
		// before any tenant recovery or listener attempt, without writing a marker.
		accounts, e := identity.Open(context.Background(), filepath.Join(root, "identity"))
		if e != nil {
			t.Fatal(e)
		}
		imports, e := accounts.SourceImportDigests(context.Background())
		accounts.Close()
		err = e
		if err == nil && len(imports) > 0 {
			err = fault.New(409, "source_import_pending", "source is not published")
		}
		var f *fault.Error
		want := "source_import_pending"
		if corrupt {
			want = "source_import_invalid"
		}
		if !errors.As(err, &f) || f.Code != want {
			t.Fatalf("historical identity bypassed gate: %v", err)
		}
		if _, err = os.Lstat(filepath.Join(root, "provisioning", "source-import.json")); !os.IsNotExist(err) {
			t.Fatal("serve synthesized source marker")
		}
		after, _ := os.ReadFile(intent)
		if string(after) != string(before) {
			t.Fatal("serve rewrote historical readiness")
		}
	}
}
