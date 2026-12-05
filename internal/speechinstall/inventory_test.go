package speechinstall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestInventoryCompleteHashesAndVersionCache(t *testing.T) {
	dir := privateRoot(t)
	os.Mkdir(filepath.Join(dir, "env"), 0700)
	os.Mkdir(filepath.Join(dir, "python"), 0700)
	os.WriteFile(filepath.Join(dir, "python", "python3"), []byte("fixed interpreter"), 0700)
	os.WriteFile(filepath.Join(dir, "env", "module.py"), []byte("fixed module"), 0600)
	os.Symlink(filepath.Join(dir, "python", "python3"), filepath.Join(dir, "env", "python"))
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	tree, e := inventoryTree(context.Background(), root, dir, []string{"env", "python"}, 1024, scope())
	if e != nil {
		t.Fatal(e)
	}
	if len(tree.inventory.Entries) != 5 || tree.inventory.Bytes != int64(len("fixed interpreter")+len("fixed module")) || !validSHA(tree.inventory.SHA256) {
		t.Fatal("incomplete inventory")
	}
	if e = checkTreeVersions(context.Background(), root, dir, tree, scope()); e != nil {
		t.Fatal(e)
	}
	before, _ := os.Stat(filepath.Join(dir, "env", "module.py"))
	os.WriteFile(filepath.Join(dir, "env", "module.py"), []byte("other module"), 0600)
	os.Chtimes(filepath.Join(dir, "env", "module.py"), before.ModTime(), before.ModTime())
	if checkTreeVersions(context.Background(), root, dir, tree, scope()) == nil {
		t.Fatal("same-size modified file passed")
	}
}
func TestInventoryUnknownAndUntrackedLinksRejected(t *testing.T) {
	for _, mode := range []string{"unknown", "outside", "untracked", "bytes", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			dir := privateRoot(t)
			os.Mkdir(filepath.Join(dir, "env"), 0700)
			os.WriteFile(filepath.Join(dir, "env", "module"), []byte("module"), 0600)
			root, _ := os.OpenRoot(dir)
			defer root.Close()
			limit := int64(1024)
			ctx := context.Background()
			if mode == "outside" {
				os.Symlink("/bin/sh", filepath.Join(dir, "env", "python"))
			}
			if mode == "untracked" {
				os.WriteFile(filepath.Join(dir, "untracked"), []byte("python"), 0700)
				os.Symlink("../untracked", filepath.Join(dir, "env", "python"))
			}
			if mode == "bytes" {
				limit = 5
			}
			if mode == "cancel" {
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			tree, e := inventoryTree(ctx, root, dir, []string{"env"}, limit, scope())
			if mode != "unknown" {
				if e == nil {
					t.Fatal("invalid inventory accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			os.WriteFile(filepath.Join(dir, "env", "unexpected.py"), []byte("code"), 0600)
			if checkTreeVersions(ctx, root, dir, tree, scope()) == nil {
				t.Fatal("unknown executable ignored")
			}
		})
	}
}
