package workspacefiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitFileSnapshotCopyRejectsChangesAndLinks(t *testing.T) {
	source, _ := filepath.EvalSymlinks(t.TempDir())
	target, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(source, 0700)
	os.Chmod(target, 0700)
	os.Mkdir(filepath.Join(source, "selected"), 0700)
	os.WriteFile(filepath.Join(source, "selected", "file.txt"), []byte("original"), 0600)
	ctx := context.Background()
	files, e := Snapshot(ctx, source, "selected", 10, 1024, 1024)
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	if e = Copy(ctx, source, target, files); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(source, "selected", "file.txt"), []byte("changed!"), 0600)
	if e = Copy(ctx, source, target, files); e == nil {
		t.Fatal("source change accepted")
	}
	bytes, _ := os.ReadFile(filepath.Join(target, "selected", "file.txt"))
	if string(bytes) != "original" {
		t.Fatal("verified target overwritten")
	}
	os.Symlink(filepath.Join(source, "selected", "file.txt"), filepath.Join(source, "selected", "link"))
	if _, e = Snapshot(ctx, source, "selected", 10, 1024, 1024); e == nil {
		t.Fatal("symlink accepted")
	}
}
