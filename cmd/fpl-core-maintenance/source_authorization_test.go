package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestSourceAuthorizationRequiresMatchingIdentityAndRetainsBusinessGate(t *testing.T) {
	ctx := context.Background()
	root, _ := sourceGateCore(t, true)
	if err := serveSourceAuthorization(ctx, root, -1, ""); err == nil {
		t.Fatal("ordinary root entered migration mode")
	}
	manager, err := tenants.New(root)
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("d", 64)
	if err = manager.BeginSourceImport(ctx, sha); err != nil {
		t.Fatal(err)
	}
	manager.Close()
	db, err := sqlite.Open(ctx, filepath.Join(root, "identity", "identity.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = serveSourceAuthorization(ctx, root, -1, ""); err == nil {
		t.Fatal("gate alone authorized identity")
	}
	counts := map[string]int64{}
	for _, table := range []string{"users", "auth_sessions", "cloud_control_factors", "cloud_control_unlocks", "identity_account_events", "identity_certification_audit_receipts", "identity_import_receipts", "identity_integration_intents", "identity_model_audit_intents", "identity_model_audit_receipts", "identity_visual_generation_approvals", "management_api_keys", "registration_invite_codes", "registration_redemptions", "security_audit_events"} {
		counts[table] = 0
	}
	counts["users"] = 1
	raw, _ := json.Marshal(identity.SourceImportReceipt{Schema: 1, SourceSHA: sha, Tables: counts})
	if _, err = db.ExecContext(ctx, "INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", sha, string(raw), "2026-01-01 00:00:00"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	// An invalid port proves all identity/gate checks pass before listening. This
	// path never opens tenants or starts task recovery; normal serve still refuses.
	err = serveSourceAuthorization(ctx, root, -1, "")
	var op *net.OpError
	if !errors.As(err, &op) {
		t.Fatal("matching preparing identity did not reach listener", err)
	}
	var f *fault.Error
	err = tenants.CheckSourceImportGate(root)
	if !errors.As(err, &f) || f.Code != "source_import_pending" {
		t.Fatal("authorization mode released business", err)
	}
	if err = run(ctx, []string{"serve-source-authorization", "--data-root", root, "--development-local-session"}); err == nil {
		t.Fatal("migration mode accepted local virtual login")
	}
}
