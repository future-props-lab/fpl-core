//go:build unix

package privatefile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func removalDirectory(t *testing.T) (*Directory, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	directory, err := OpenDirectory(root, "work", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { directory.Close() })
	return directory, filepath.Join(root, "work")
}
func removalBody(want string) func(*os.File) error {
	return func(file *os.File) error {
		body, err := io.ReadAll(file)
		if err != nil {
			return err
		}
		if string(body) != want {
			return errors.New("different original")
		}
		return nil
	}
}
func TestRemoveFileChecksQuarantinedOriginalAndSupportsMarkerLeaf(t *testing.T) {
	directory, root := removalDirectory(t)
	ctx := context.Background()
	for _, name := range []string{"original.bin", "stage.json"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("owned"), 0600); err != nil {
			t.Fatal(err)
		}
		calls := 0
		if err := directory.RemoveFile(ctx, name, func(file *os.File) error { calls++; return removalBody("owned")(file) }); err != nil {
			t.Fatal(err)
		}
		if calls != 2 {
			t.Fatal("quarantined descriptor was not checked", calls)
		}
		if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := directory.RemoveFile(ctx, name, func(*os.File) error { t.Fatal("absent cleanup got a file"); return nil }); err != nil {
			t.Fatal(err)
		}
	}
}
func TestRemoveFileRejectsLinksFIFOAndChangedNamedTarget(t *testing.T) {
	for _, mode := range []string{"link", "fifo", "replaced-before-quarantine", "replaced-during-quarantine"} {
		t.Run(mode, func(t *testing.T) {
			directory, root := removalDirectory(t)
			ctx := context.Background()
			path := filepath.Join(root, "original")
			outside := filepath.Join(root, "unrelated")
			os.WriteFile(outside, []byte("unrelated"), 0600)
			switch mode {
			case "link":
				os.Symlink(outside, path)
			case "fifo":
				if err := unix.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			default:
				os.WriteFile(path, []byte("owned"), 0600)
			}
			calls := 0
			err := directory.RemoveFile(ctx, "original", func(file *os.File) error {
				calls++
				if err := removalBody("owned")(file); err != nil {
					return err
				}
				if mode == "replaced-before-quarantine" && calls == 1 {
					if err := os.Rename(path, filepath.Join(root, "held-original")); err != nil {
						return err
					}
					return os.WriteFile(path, []byte("replacement"), 0600)
				}
				if mode == "replaced-during-quarantine" && calls == 2 {
					names, err := os.ReadDir(root)
					if err != nil {
						return err
					}
					for _, name := range names {
						if strings.HasPrefix(name.Name(), ".fpl-remove-") {
							q := filepath.Join(root, name.Name())
							if err := os.Rename(q, filepath.Join(root, "held-original")); err != nil {
								return err
							}
							return os.WriteFile(q, []byte("replacement"), 0600)
						}
					}
					return errors.New("quarantine not found")
				}
				return nil
			})
			if err == nil {
				t.Fatal("unsafe cleanup succeeded", mode)
			}
			data, readErr := os.ReadFile(outside)
			if readErr != nil || string(data) != "unrelated" {
				t.Fatal("unrelated bytes changed", readErr)
			}
			if strings.HasPrefix(mode, "replaced") {
				body, err := os.ReadFile(filepath.Join(root, "held-original"))
				if err != nil || string(body) != "owned" {
					t.Fatal("owned bytes were deleted", err)
				}
				body, err = os.ReadFile(path)
				if err != nil || string(body) != "replacement" {
					t.Fatal("replacement was deleted", err)
				}
			}
		})
	}
}
func TestRemoveFileFailedRestoreKeepsQuarantineAndNeverOverwritesNewName(t *testing.T) {
	directory, root := removalDirectory(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(root, "original"), []byte("owned"), 0600)
	calls := 0
	err := directory.RemoveFile(ctx, "original", func(*os.File) error {
		calls++
		if calls == 2 {
			if err := os.WriteFile(filepath.Join(root, "original"), []byte("new name"), 0600); err != nil {
				return err
			}
			return errors.New("late check rejected")
		}
		return nil
	})
	if !errors.Is(err, ErrFileRemovalUnconfirmed) {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(root, "original"))
	if err != nil || string(body) != "new name" {
		t.Fatal("new name overwritten", err)
	}
	names, _ := os.ReadDir(root)
	found := false
	for _, name := range names {
		if strings.HasPrefix(name.Name(), ".fpl-remove-") {
			body, err := os.ReadFile(filepath.Join(root, name.Name()))
			if err != nil || string(body) != "owned" {
				t.Fatal(err)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("unknown quarantine bytes discarded")
	}
}
func TestRemoveFileCancellationAncestorSwapAndConcurrentIndependentNames(t *testing.T) {
	directory, root := removalDirectory(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(root, "cancelled"), []byte("owned"), 0600)
	canceled, cancel := context.WithCancel(ctx)
	calls := 0
	err := directory.RemoveFile(canceled, "cancelled", func(*os.File) error {
		calls++
		if calls == 2 {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(root, "cancelled")); err != nil || string(body) != "owned" {
		t.Fatal("cancelled cleanup lost original", err)
	}
	parent, err := directory.Child("parent", true)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if err = os.WriteFile(filepath.Join(root, "parent", "own"), []byte("owned"), 0600); err != nil {
		t.Fatal(err)
	}
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(outside, 0700)
	os.WriteFile(filepath.Join(outside, "own"), []byte("external"), 0600)
	if err = os.Rename(filepath.Join(root, "parent"), filepath.Join(root, "held")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(root, "parent")); err != nil {
		t.Fatal(err)
	}
	if err = parent.RemoveFile(ctx, "own", removalBody("owned")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(outside, "own")); err != nil || string(data) != "external" {
		t.Fatal("ancestor swap redirected removal", err)
	}
	var workers sync.WaitGroup
	for i := range 8 {
		name := string(rune('a' + i))
		os.WriteFile(filepath.Join(root, name), []byte("owned"), 0600)
		workers.Go(func() {
			if err := directory.RemoveFile(ctx, name, removalBody("owned")); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
}
