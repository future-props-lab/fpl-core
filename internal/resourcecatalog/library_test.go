package resourcecatalog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func catalogFixture(t *testing.T) (*Library, Source, string) {
	t.Helper()
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if b, e := exec.Command("/usr/bin/git", append([]string{"-C", root}, args...)...).CombinedOutput(); e != nil {
			t.Fatalf("git fixture: %v %s", e, b)
		}
	}
	run("init", "-q")
	run("remote", "add", "origin", Official().URL+".git")
	os.Mkdir(filepath.Join(root, "skill"), 0700)
	os.WriteFile(filepath.Join(root, "skill/SKILL.md"), []byte("# Actual content"), 0600)
	os.WriteFile(filepath.Join(root, "skill/resource.yaml"), []byte(`id: test-skill
name: Actual skill
description: Immutable test resource
type: skill
version: 1.0.0
license: MIT
status: draft
format: agent-skill
entry: SKILL.md
files: [SKILL.md]
targets: [视觉创作工坊]
`), 0600)
	run("add", ".")
	run("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "initial")
	return New(root), Official(), root
}
func TestCatalogUsesActualImmutableGitObjectsAndDeclaredPaths(t *testing.T) {
	l, s, root := catalogFixture(t)
	ctx := context.Background()
	c, e := l.Catalog(ctx, s, "", false)
	if e != nil || len(c.Items) != 1 {
		t.Fatal(c, e)
	}
	if c.Items[0].Installable {
		t.Fatal("draft advertised as installed/installable")
	}
	os.WriteFile(filepath.Join(root, "skill/SKILL.md"), []byte("UNCOMMITTED REPLACEMENT"), 0600)
	detail, e := l.Detail(ctx, s, c.Revision, c.Items[0].Key)
	if e != nil || detail["content"] != "# Actual content" {
		t.Fatal("read mutable checkout", e)
	}
	if _, e := l.File(ctx, s, c.Revision, c.Items[0].Key, "../.git/config"); e == nil {
		t.Fatal("undeclared path exposed")
	}
	if _, e := l.Detail(ctx, s, "HEAD", c.Items[0].Key); e == nil {
		t.Fatal("detail accepted floating revision")
	}
}
func TestCatalogRejectsSymlinkAndMissingDeclaredEntry(t *testing.T) {
	l, s, root := catalogFixture(t)
	os.Remove(filepath.Join(root, "skill/SKILL.md"))
	os.Symlink("/etc/hosts", filepath.Join(root, "skill/SKILL.md"))
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "symlink"}} {
		if b, e := exec.Command("/usr/bin/git", append([]string{"-C", root}, args...)...).CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	if _, e := l.Catalog(context.Background(), s, "", true); e == nil {
		t.Fatal("symlink resource accepted")
	}
}
func TestRepositoryRejectsCredentialsCommandsAndNonGitHubHosts(t *testing.T) {
	for _, u := range []string{"https://user:secret@github.com/owner/repo", "http://github.com/owner/repo", "https://localhost/owner/repo", "https://github.com/owner/repo?token=secret", "https://github.com/owner/../repo"} {
		if _, e := repository(Source{URL: u}); e == nil {
			t.Fatal("bad repository accepted")
		}
	}
}
