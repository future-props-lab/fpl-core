package privatefile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootedDirectoryRemovalDoesNotFollowLinksOrTouchSibling(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	keep := filepath.Join(outside, "keep")
	os.WriteFile(keep, []byte("keep-external-original"), 0600)
	target := filepath.Join(root, "workspaces", "owned")
	os.MkdirAll(filepath.Join(target, "nested"), 0700)
	os.WriteFile(filepath.Join(target, "nested", "output"), []byte("owned"), 0600)
	os.MkdirAll(filepath.Join(root, "workspaces", "sibling"), 0700)
	os.WriteFile(filepath.Join(root, "workspaces", "sibling", "keep"), []byte("keep-sibling"), 0600)
	os.Symlink(outside, filepath.Join(target, "linked-directory"))
	os.Symlink(keep, filepath.Join(target, "linked-file"))
	if exists, err := DirectoryExists(root, "workspaces/owned"); err != nil || !exists {
		t.Fatal(exists, err)
	}
	if err := RemoveDirectory(root, "workspaces/owned"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveDirectory(root, "workspaces/owned"); err != nil {
		t.Fatal("idempotent cleanup failed", err)
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "keep-external-original" {
		t.Fatal("external target changed", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "workspaces", "sibling", "keep")); err != nil || string(data) != "keep-sibling" {
		t.Fatal("sibling changed", err)
	}
}
func TestRootedDirectoryRejectsLinkedAncestorsTargetsAndTraversal(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.Mkdir(filepath.Join(outside, "owned"), 0700)
	os.WriteFile(filepath.Join(outside, "owned", "keep"), []byte("keep"), 0600)
	os.Symlink(outside, filepath.Join(root, "linked"))
	os.Mkdir(filepath.Join(root, "normal"), 0700)
	os.Symlink(filepath.Join(outside, "owned"), filepath.Join(root, "normal", "link"))
	for _, relative := range []string{"linked/owned", "normal/link", "../owned", "/owned", "normal/../owned", "normal//owned", ""} {
		if _, err := DirectoryExists(root, relative); err == nil {
			t.Fatal("unsafe check accepted", relative)
		}
		if err := RemoveDirectory(root, relative); err == nil {
			t.Fatal("unsafe deletion accepted", relative)
		}
	}
	if data, err := os.ReadFile(filepath.Join(outside, "owned", "keep")); err != nil || string(data) != "keep" {
		t.Fatal("external data changed", err)
	}
	if exists, err := DirectoryExists(root, "missing/owned"); err != nil || exists {
		t.Fatal("missing descendant", exists, err)
	}
	if err := RemoveDirectory(root, "missing/owned"); err != nil {
		t.Fatal(err)
	}
	if _, err := DirectoryExists(filepath.Join(root, "missing-root"), "owned"); err == nil {
		t.Fatal("missing root treated as empty")
	}
}
