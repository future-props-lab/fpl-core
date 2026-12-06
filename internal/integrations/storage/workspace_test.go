package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

func workspaceCipher(t *testing.T) *secrets.Cipher {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	c, e := secrets.Initialize(root)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func workspaceTarget(t *testing.T) *Store {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	s, e := Create(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func workspaceSource(t *testing.T) (*Store, *WorkspaceSnapshot, *secrets.Cipher, string) {
	t.Helper()
	s, root, _ := seedSkillFiles(t)
	ctx := context.Background()
	var bytes int64
	filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			i, _ := d.Info()
			bytes += i.Size()
		}
		return e
	})
	if _, e := s.db.Exec("UPDATE integration_skill_versions SET expanded_bytes=?", bytes); e != nil {
		t.Fatal(e)
	}
	old := workspaceCipher(t)
	encoded, e := old.Encrypt("synthetic-private-token")
	if e != nil {
		t.Fatal(e)
	}
	sourceTestInsert(t, s.db, "integration_tool_apis", map[string]any{"id": "tool", "owner_user_id": "local-owner", "name": "Owned tool", "secret_ciphertext": encoded})
	snapshot, e := ReadWorkspace(ctx, s.root, old, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(snapshot.Close)
	return s, snapshot, old, root
}
func TestNativeWorkspaceRekeysAndRetainsAllSkillsWithoutExecution(t *testing.T) {
	source, snapshot, old, sourceFiles := workspaceSource(t)
	ctx := context.Background()
	target := workspaceTarget(t)
	next := workspaceCipher(t)
	binding := strings.Repeat("a", 64)
	receipt, e := target.ImportWorkspace(ctx, snapshot, old, next, binding)
	if e != nil || receipt.Rows["integration_skills"] != 1 || receipt.SkillFiles != 3 {
		t.Fatal(receipt, e)
	}
	var ciphertext string
	if e = target.db.QueryRow("SELECT secret_ciphertext FROM integration_tool_apis WHERE id='tool'").Scan(&ciphertext); e != nil {
		t.Fatal(e)
	}
	plain, e := next.Decrypt(ciphertext)
	if e != nil || plain != "synthetic-private-token" {
		t.Fatal(e)
	}
	if _, e = old.Decrypt(ciphertext); e == nil {
		t.Fatal("old key domain retained")
	}
	got, e := target.SkillText(ctx, "skill", "v1", "SKILL.md")
	if e != nil || !strings.Contains(got.Content, "Actual skill content") {
		t.Fatal(got, e)
	}
	retry, e := target.ImportWorkspace(ctx, snapshot, old, next, binding)
	if e != nil || string(workspaceJSON(retry)) != string(workspaceJSON(receipt)) {
		t.Fatal(retry, e)
	}
	if e = VerifyWorkspaceArchive(ctx, target.root, receipt.PlanSHA256); e != nil {
		t.Fatal(e)
	}
	// Current rows and active files may change after activation, but the exact
	// initial Skill remains in an independently verified private archive.
	if _, e = target.db.Exec("UPDATE integration_skills SET enabled=0,revision=revision+1"); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(target.root, "accounts/local-owner/integrations/skills/skill/v1/SKILL.md")); e != nil {
		t.Fatal(e)
	}
	if e = VerifyWorkspaceArchive(ctx, target.root, receipt.PlanSHA256); e != nil {
		t.Fatal(e)
	}
	if _, e = source.db.Exec("UPDATE integration_skills SET name='changed'"); e != nil {
		t.Fatal(e)
	}
	if e = snapshot.Check(ctx); e == nil {
		t.Fatal("source row change accepted")
	}
	if e = os.WriteFile(filepath.Join(sourceFiles, "SKILL.md"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = target.ImportWorkspace(ctx, snapshot, old, next, binding); e == nil {
		t.Fatal("changed source accepted")
	}
}
func TestNativeWorkspaceRejectsIgnoredInsertAndMissingSkillFiles(t *testing.T) {
	_, snapshot, old, root := workspaceSource(t)
	ctx := context.Background()
	target := workspaceTarget(t)
	next := workspaceCipher(t)
	if _, e := target.db.Exec(`CREATE TRIGGER ignore_import BEFORE INSERT ON integration_skills BEGIN SELECT RAISE(IGNORE); END`); e != nil {
		t.Fatal(e)
	}
	if _, e := target.ImportWorkspace(ctx, snapshot, old, next, strings.Repeat("b", 64)); e == nil {
		t.Fatal("ignored SQL reported success")
	}
	if e := target.RequireEmpty(ctx); e != nil {
		t.Fatal("partial SQL transaction remained", e)
	}
	if e := os.Remove(filepath.Join(root, "SKILL.md")); e != nil {
		t.Fatal(e)
	}
	if e := snapshot.Check(ctx); e == nil {
		t.Fatal("missing source bytes accepted")
	}
}
