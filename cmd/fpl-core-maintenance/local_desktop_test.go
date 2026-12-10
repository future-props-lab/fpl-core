package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestLocalDesktopRequestRejectsAmbiguousOrBrowserInputs(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0700)
	q := localDesktopRequest{CoreRoot: filepath.Join(dir, "core"), IdentitySHA: strings.Repeat("a", 64), AccountID: "original", CoreOrigin: "http://127.0.0.1:19310", ApplicationID: "dsh-visual-workshop", ApplicationOrigin: "http://127.0.0.1:9361", OutputDirectory: dir}
	raw, _ := json.Marshal(q)
	file := filepath.Join(dir, "request.json")
	if err = privatefile.Write(file, raw); err != nil {
		t.Fatal(err)
	}
	if got, e := readLocalDesktopRequest(file); e != nil || got != q {
		t.Fatal("valid private request", e)
	}
	for _, invalid := range []string{strings.TrimSuffix(string(raw), "}") + `,"account_id":"other"}`, strings.Replace(string(raw), `"account_id"`, `"Account_ID"`, 1), strings.Replace(string(raw), q.CoreOrigin, "https://external.invalid", 1), strings.Replace(string(raw), q.ApplicationID, "dsh-unpublished-application", 1), string(raw) + `{}`, strings.Replace(string(raw), `"original"`, `null`, 1)} {
		privatefile.Write(file, []byte(invalid))
		if _, e := readLocalDesktopRequest(file); e == nil {
			t.Fatal("ambiguous private request admitted")
		}
	}
}

func TestConfigureLocalDesktopIsStoppedRetryableAndRetainsImportBarrier(t *testing.T) {
	ctx := context.Background()
	root, _ := sourceGateCore(t, false)
	accounts, err := identity.Open(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	original, err := accounts.Create(ctx, "original-desktop", "Original", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	accounts.Close()
	sha := strings.Repeat("e", 64)
	profiles, err := tenants.New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = profiles.BeginSourceImport(ctx, sha); err != nil {
		t.Fatal(err)
	}
	profiles.Close()
	db, err := sqlite.Open(ctx, filepath.Join(root, "identity", "identity.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, name := range []string{"users", "auth_sessions", "cloud_control_factors", "cloud_control_unlocks", "identity_account_events", "identity_certification_audit_receipts", "identity_import_receipts", "identity_integration_intents", "identity_model_audit_intents", "identity_model_audit_receipts", "identity_visual_generation_approvals", "management_api_keys", "registration_invite_codes", "registration_redemptions", "security_audit_events"} {
		counts[name] = 0
	}
	counts["users"] = 1
	receipt, _ := json.Marshal(identity.SourceImportReceipt{Schema: 1, SourceSHA: sha, Tables: counts})
	if _, err = db.ExecContext(ctx, "INSERT INTO identity_go_snapshot_imports VALUES(?,?,?)", sha, string(receipt), "2026-01-01 00:00:00"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	dir := filepath.Join(filepath.Dir(root), "desktop-proof")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	q := localDesktopRequest{CoreRoot: root, IdentitySHA: sha, AccountID: original.ID, CoreOrigin: "http://127.0.0.1:19310", ApplicationID: "dsh-visual-workshop", ApplicationOrigin: "http://127.0.0.1:9361", OutputDirectory: dir}
	request := filepath.Join(dir, "request.json")
	privatefile.JSON(request, q)
	for range 2 {
		if err = configureLocalDesktop(ctx, request); err != nil {
			t.Fatal("stopped configure/retry", err)
		}
	}
	raw, err := privatefile.Read(filepath.Join(dir, "installation.json"), 16<<10)
	if err != nil {
		t.Fatal(err)
	}
	var grant protocol.InstallationGrant
	if json.Unmarshal(raw, &grant) != nil || grant.AccountID != original.ID || grant.Client == nil {
		t.Fatal("original binding lost")
	}
	db, err = sqlite.Open(ctx, filepath.Join(root, "identity", "identity.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	err = db.QueryRow("SELECT count(*) FROM account_session").Scan(&n)
	db.Close()
	if err != nil || n != 0 {
		t.Fatal("configuration created a user session", n, err)
	}
	if tenants.CheckSourceImportGate(root) == nil {
		t.Fatal("desktop config released business gate")
	}
	q.AccountID = "different-original"
	privatefile.JSON(request, q)
	if configureLocalDesktop(ctx, request) == nil {
		t.Fatal("retry rebound original account")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "installation.json"))
	if string(raw) != string(after) {
		t.Fatal("conflict replaced original proof")
	}
}
