package tenants

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func sourceGateFixture(t *testing.T) (string, *Manager) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	for _, d := range []string{"accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return root, m
}
func expectSourceGate(t *testing.T, err error, code string) {
	t.Helper()
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != code {
		t.Fatalf("expected gate %s, got %v", code, err)
	}
}
func TestSourceImportGateCrashBeforeProfilesAndDirectPrepare(t *testing.T) {
	ctx := context.Background()
	root, m := sourceGateFixture(t)
	sha := strings.Repeat("a", 64)
	if err := m.BeginSourceImport(ctx, sha); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "provisioning", sourceImportGateName))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("gate was not privately persisted")
	}
	m.Close()
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	a := protocol.Account{ID: "imported", Active: true}
	_, err = reopened.Open(ctx, a)
	expectSourceGate(t, err, "source_import_pending")
	if err := reopened.BeginSourceImport(ctx, sha); err != nil {
		t.Fatal("same source cannot resume", err)
	}
	if err := reopened.PrepareMigration(ctx, a, sha); err != nil {
		t.Fatal(err)
	}
	_, err = reopened.Open(ctx, a)
	expectSourceGate(t, err, "source_import_pending")
	var record intent
	raw, _ := os.ReadFile(filepath.Join(root, "provisioning", key(a.ID)+".json"))
	if json.Unmarshal(raw, &record) != nil || record.Status != "prepared" || record.MigrationSource != sha {
		t.Fatal("Open changed source preparation")
	}
	if err := reopened.BeginSourceImport(ctx, strings.Repeat("b", 64)); err == nil {
		t.Fatal("different source adopted gate")
	}
	root2, direct := sourceGateFixture(t)
	if err := direct.PrepareMigration(ctx, a, sha); err != nil {
		t.Fatal(err)
	}
	expectSourceGate(t, CheckSourceImportGate(root2), "source_import_pending")
	// Incomplete private preparation after a crash remains blocked before any
	// profile/store validation or recovery can change partially staged business.
	os.Remove(filepath.Join(root2, "accounts", key(a.ID), "profile.json"))
	_, err = direct.Open(ctx, a)
	expectSourceGate(t, err, "source_import_pending")
}
func TestSourceImportGateCallerLifecycleLockNotReentered(t *testing.T) {
	ctx := context.Background()
	root, m := sourceGateFixture(t)
	lock, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	sha := strings.Repeat("c", 64)
	if err := m.BeginSourceImport(ctx, sha); err != nil {
		t.Fatal("provider lifecycle lock reentered", err)
	}
	if err := m.PrepareMigration(ctx, protocol.Account{ID: "offline-import", Active: false}, sha); err != nil {
		t.Fatal("direct prepare nested lifecycle or Manager lock", err)
	}
	expectSourceGate(t, CheckSourceImportGate(root), "source_import_pending")
}
func TestSourceImportGateRejectsCorruptionAndKeepsBarrier(t *testing.T) {
	bad := []string{`{}`, `{"schema_version":1,"kind":"source-import","state":"complete","identity_source_sha256":"` + strings.Repeat("a", 64) + `"}`, `{"schema_version":1,"kind":"source-import","state":"preparing","identity_source_sha256":"bad"}`, `{"schema_version":1,"kind":"source-import","state":"preparing","state":"preparing","identity_source_sha256":"` + strings.Repeat("a", 64) + `"}`, `{"schema_version":1,"kind":"source-import","state":"preparing","identity_source_sha256":"` + strings.Repeat("a", 64) + `","unknown":true}`, `null`}
	for _, raw := range bad {
		root, m := sourceGateFixture(t)
		path := filepath.Join(root, "provisioning", sourceImportGateName)
		os.WriteFile(path, []byte(raw), 0600)
		expectSourceGate(t, CheckSourceImportGate(root), "source_import_invalid")
		if err := m.BeginSourceImport(context.Background(), strings.Repeat("a", 64)); err == nil {
			t.Fatal("corrupt gate repaired silently")
		}
		after, _ := os.ReadFile(path)
		if string(after) != raw {
			t.Fatal("corrupt gate overwritten")
		}
	}
	root, m := sourceGateFixture(t)
	path := filepath.Join(root, "provisioning", sourceImportGateName)
	os.Symlink(filepath.Join(root, "missing"), path)
	expectSourceGate(t, CheckSourceImportGate(root), "source_import_invalid")
	if m.BeginSourceImport(context.Background(), strings.Repeat("a", 64)) == nil {
		t.Fatal("gate symlink accepted")
	}
}
func TestSourceImportGateCoversCachedAndHistoricalReadyAccounts(t *testing.T) {
	ctx := context.Background()
	root, m := sourceGateFixture(t)
	a := protocol.Account{ID: "normal", Active: true}
	if err := m.Prepare(ctx, a); err != nil {
		t.Fatal(err)
	}
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.BeginSourceImport(ctx, strings.Repeat("a", 64)); err == nil {
		t.Fatal("live manager entered offline import")
	}
	if err := privatefile.JSON(filepath.Join(root, "provisioning", sourceImportGateName), sourceImportGate{1, "source-import", "preparing", strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	_, err = m.Open(ctx, a)
	expectSourceGate(t, err, "source_import_pending")
	if m.opened[a.ID] != tenant {
		t.Fatal("gate destroyed active content")
	}
	for _, status := range []string{"prepared", "ready"} {
		root, m := sourceGateFixture(t)
		a := protocol.Account{ID: "legacy-import-" + status, Active: true}
		if err := m.Prepare(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := privatefile.JSON(filepath.Join(root, "provisioning", key(a.ID)+".json"), intent{1, a.ID, status, strings.Repeat("d", 64)}); err != nil {
			t.Fatal(err)
		}
		_, err := m.Open(ctx, a)
		expectSourceGate(t, err, "source_import_pending")
	}
}
func TestSourceImportGateLeavesNormalAndFirstAdminCompatible(t *testing.T) {
	for _, first := range []bool{false, true} {
		root, m := sourceGateFixture(t)
		a := protocol.Account{ID: "fresh-real-account", Active: true, Role: "admin"}
		var err error
		if first {
			err = m.PrepareFirstAdmin(context.Background(), a)
		} else {
			err = m.Prepare(context.Background(), a)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckSourceImportGate(root); err != nil {
			t.Fatal("normal provisioning fenced", err)
		}
		if _, err = m.Open(context.Background(), a); err != nil {
			t.Fatal("normal/first-admin Open fenced", err)
		}
	}
	root, m := sourceGateFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.BeginSourceImport(ctx, strings.Repeat("a", 64)); err != context.Canceled {
		t.Fatal(err)
	}
	if err := CheckSourceImportGate(root); err != nil {
		t.Fatal("cancelled preflight left gate", err)
	}
	// Refusing an already normal profile must not manufacture a global outage.
	a := protocol.Account{ID: "existing-normal", Active: true}
	if err := m.Prepare(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if m.PrepareMigration(context.Background(), a, strings.Repeat("a", 64)) == nil {
		t.Fatal("adopted ordinary profile")
	}
	if err := CheckSourceImportGate(root); err != nil {
		t.Fatal("failed adoption wrote a gate", err)
	}
}
