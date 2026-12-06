package identity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceAccountTransferRetainsOriginalIdentityWithoutOtherAccountsOrNewOwner(t *testing.T) {
	s, sourceRoot := testStore(t)
	ctx := context.Background()
	a, err := s.Create(ctx, "original-workspace", "Original", "synthetic-password-123", "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Create(ctx, "another-workspace", "Other", "synthetic-password-456", "user", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE users SET revision=9007199254740993,email='person@example.invalid',email_normalized='person@example.invalid' WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.SnapshotWorkspaceAccount(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	reader, err := ReadWorkspaceAccount(ctx, sourceRoot, a.ID)
	if err != nil {
		t.Fatal("read-only export of live native source", err)
	}
	reader.Close()
	if _, err = s.Account(ctx, a.ID); err != nil {
		t.Fatal("closing read-only export closed source", err)
	}
	if _, err = json.Marshal(snapshot); err == nil {
		t.Fatal("private identity serialized")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	target, err := InitializeFromWorkspaceAccount(ctx, root, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	all, err := target.Accounts(ctx)
	if err != nil || len(all) != 1 || all[0].ID != a.ID || all[0].Legacy || all[0].Revision != 9007199254740993 {
		t.Fatal("original identity or account isolation lost", err)
	}
	var before, after string
	if err = s.db.QueryRow(`SELECT password_hash FROM users WHERE id=?`, a.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err = target.db.QueryRow(`SELECT password_hash FROM users WHERE id=?`, a.ID).Scan(&after); err != nil || before != after || after == "" {
		t.Fatal("password changed", err)
	}
	if _, err = target.LocalOwner(ctx); err == nil {
		t.Fatal("manufactured bootstrap owner")
	}
	if _, err = InitializeFromWorkspaceAccount(ctx, root, snapshot); err == nil {
		t.Fatal("overwrote existing target")
	}
	if _, err = s.db.Exec(`UPDATE users SET display_name='Changed',revision=revision+1 WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Check(ctx); err == nil {
		t.Fatal("source changed without invalidating transfer")
	}
	root2, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root2, 0700)
	if _, err = InitializeFromWorkspaceAccount(ctx, root2, snapshot); err == nil {
		t.Fatal("stale account copied")
	}
	if _, err = os.Stat(filepath.Join(root2, "identity.db")); !os.IsNotExist(err) {
		t.Fatal("stale snapshot created target")
	}
	snapshot.Close()
	if err = snapshot.Check(ctx); err == nil {
		t.Fatal("closed snapshot remained authorized")
	}
	if strings.Contains(strings.TrimSpace(before), "synthetic-password-123") {
		t.Fatal("fixture unexpectedly stored plaintext")
	}
}
