package assets

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOriginalOpenRejectsParentEscapeAndFIFOAfterInspection(t *testing.T) {
	for _, mode := range []string{"parent-escape", "fifo", "leaf-symlink"} {
		t.Run(mode, func(t *testing.T) {
			store, _, _ := assetFixture(t)
			uploaded, err := store.UploadLibrary(context.Background(), "owner", Upload{RequestID: "generated", Filename: "synthetic.txt", MIME: "text/plain", Data: []byte("Generated"), MaxBytes: 1024})
			if err != nil {
				t.Fatal(err)
			}
			a, err := store.Describe(context.Background(), "owner", uploaded.ID)
			if err != nil {
				t.Fatal(err)
			}
			path, err := store.path(a)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "parent-escape":
				parent := filepath.Dir(path)
				if err := os.Rename(parent, parent+"-retained"); err != nil {
					t.Fatal(err)
				}
				outside := t.TempDir()
				if err := os.WriteFile(filepath.Join(outside, filepath.Base(path)), []byte("Generated"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, parent); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "leaf-symlink":
				if err := os.Rename(path, path+"-retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+"-retained", path); err != nil {
					t.Fatal(err)
				}
			}
			f, _, err := store.openOriginal(path, info, a)
			if f != nil {
				f.Close()
			}
			if err == nil {
				t.Fatal("changed original opened after metadata inspection")
			}
		})
	}
}
