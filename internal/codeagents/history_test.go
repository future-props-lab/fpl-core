package codeagents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDeploymentHistoryRetainsPrivateProfilesWithoutActivatingOrReplacingConfig(t *testing.T) {
	ctx := context.Background()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	if e = Initialize(root, "source-instance"); e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(root, "agent-runtime")
	if e = os.WriteFile(filepath.Join(source, "profiles", "auth.json"), []byte(`{"token":"synthetic-private-auth"}`), 0600); e != nil {
		t.Fatal(e)
	}
	snapshot, e := ReadHistory(ctx, root, "source-instance")
	if e != nil {
		t.Fatal(e)
	}
	target, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(target, 0700)
	if e = Initialize(target, "independent-target"); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(filepath.Join(target, "agent-runtime/config.json"))
	if e != nil {
		t.Fatal(e)
	}
	archive := filepath.Join(target, "source-agent-history")
	os.Mkdir(archive, 0700)
	receipt, e := snapshot.Preserve(ctx, archive)
	if e != nil {
		t.Fatal(e)
	}
	if receipt.Files != 1 || receipt.State != "preserved_not_activated" {
		t.Fatal(receipt)
	}
	if e = VerifyHistory(ctx, archive, receipt); e != nil {
		t.Fatal(e)
	}
	after, e := os.ReadFile(filepath.Join(target, "agent-runtime/config.json"))
	if e != nil || string(before) != string(after) {
		t.Fatal("target deployment replaced")
	}
	if _, e = os.Stat(filepath.Join(target, "agent-runtime/profiles/auth.json")); !os.IsNotExist(e) {
		t.Fatal("historical auth silently activated")
	}
	os.WriteFile(filepath.Join(archive, "profiles/auth.json"), []byte("changed"), 0600)
	if e = VerifyHistory(ctx, archive, receipt); e == nil {
		t.Fatal("modified private history accepted")
	}
	os.WriteFile(filepath.Join(source, "profiles/extra"), []byte("new"), 0600)
	if e = snapshot.Check(ctx); e == nil {
		t.Fatal("new source profile file ignored")
	}
}
