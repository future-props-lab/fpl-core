package tenants

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestAccountStorageIsolationAndRestart(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	for _, dir := range []string{"identity", "accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := identity.Initialize(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer accounts.Close()
	owner, err := accounts.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := InitializeProfile(ctx, root, owner.ID); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, err := accounts.CreatePrepared(ctx, "tester", "Tester", "a-long-test-password", "user", "", m.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	local, err := m.Open(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tenant.Store.SaveConfig(ctx, "private", json.RawMessage(`{"value":"account-only"}`), 0); err != nil {
		t.Fatal(err)
	}
	cfg, err := local.Store.Config(ctx, "private", json.RawMessage(`null`))
	if err != nil || string(cfg.Value) != "null" {
		t.Fatal("account data leaked", err)
	}
	records, err := tenant.Assistant.Records(a.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := records.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owned, runDetail, err := records.AdmitOwnedRun(ctx, conversation.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), tenant.AssistantBoot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Append(ctx, json.RawMessage(`{"kind":"assistant_delta","payload":{"text":"重启前已保存"},"idempotency_key":"first"}`)); err != nil {
		t.Fatal(err)
	}
	var run struct {
		ID string `json:"id"`
	}
	json.Unmarshal(runDetail.Run, &run)
	previousBoot := tenant.AssistantBoot
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	m, err = New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tenant, err = m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if tenant.AssistantBoot == "" || tenant.AssistantBoot == previousBoot {
		t.Fatal("restart reused assistant process ownership")
	}
	records, err = tenant.Assistant.Records(a.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	runDetail, err = records.Run(ctx, conversation.ID, run.ID)
	if err != nil || !strings.Contains(string(runDetail.Run), `"status":"interrupted"`) || !strings.Contains(string(runDetail.Run), "重启前已保存") {
		t.Fatal("account startup lost or replayed owned run", string(runDetail.Run), err)
	}
	cfg, err = tenant.Store.Config(ctx, "private", json.RawMessage(`null`))
	if err != nil || string(cfg.Value) != `{"value":"account-only"}` {
		t.Fatal("restart lost data", err)
	}
	data, err := privatefile.Read(filepath.Join(root, "provisioning", key(a.ID)+".json"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	var journal intent
	if err := json.Unmarshal(data, &journal); err != nil || journal.Status != "ready" {
		t.Fatal("provisioning receipt", err)
	}
}

func TestMigrationProvisioningReusesOnlyTheSameUnpublishedSource(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	for _, name := range []string{"accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := protocol.Account{ID: "synthetic-imported-account", Active: false}
	for range 2 {
		if err := m.PrepareMigration(ctx, a, strings.Repeat("a", 64)); err != nil {
			t.Fatal("known import preparation not reusable", err)
		}
	}
	if err := m.PrepareMigration(ctx, a, strings.Repeat("b", 64)); err == nil {
		t.Fatal("existing profile adopted by a different source")
	}
	if err := m.Prepare(ctx, a); err == nil {
		t.Fatal("normal creation overwrote migration preparation")
	}
	b := protocol.Account{ID: "synthetic-normal-account", Active: true}
	if err := m.Prepare(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := m.PrepareMigration(ctx, b, strings.Repeat("a", 64)); err == nil {
		t.Fatal("migration adopted a normally created profile")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.PrepareMigration(ctx, a, strings.Repeat("a", 64)); err == nil {
		t.Fatal("closed provider reused preparation")
	}
}

func TestMissingAndWrongProfileNeverInitialize(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	for _, dir := range []string{"accounts", "provisioning"} {
		os.Mkdir(filepath.Join(root, dir), 0700)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := identity.Account{ID: "../../unexpected", Active: true}
	if _, err := m.Open(ctx, a); err == nil {
		t.Fatal("missing profile silently initialized")
	}
	if _, err := os.Stat(m.location(a)); !os.IsNotExist(err) {
		t.Fatal("missing profile modified")
	}
	if err := m.Prepare(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := privatefile.JSON(filepath.Join(m.location(a), "profile.json"), profile{1, "wrong-account"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open(ctx, a); err == nil {
		t.Fatal("wrong owner accepted")
	}
	if err := m.Prepare(ctx, a); err == nil {
		t.Fatal("existing account overwritten")
	}
}

func TestProvisionFailureRollsBackAccountAndInvitation(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	accounts, err := identity.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer accounts.Close()
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := accounts.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := accounts.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := accounts.Session(ctx, credentials.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	_, invite, err := (identity.Invitations{Store: accounts, Cipher: cipher}).Create(ctx, admin, "Rollback invitation", 1, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = accounts.CreatePrepared(ctx, "rollback", "Rollback", "a-long-test-password", "user", invite, func(context.Context, identity.Account) error { return fmt.Errorf("provision unavailable") })
	if err == nil {
		t.Fatal("failed provisioning accepted")
	}
	all, err := accounts.Accounts(ctx)
	if err != nil || len(all) != 1 {
		t.Fatal("partial account committed", err)
	}
	if _, err := accounts.Create(ctx, "rollback", "Rollback", "a-long-test-password", "user", invite); err != nil {
		t.Fatal("invitation consumed by failed provisioning", err)
	}
}
