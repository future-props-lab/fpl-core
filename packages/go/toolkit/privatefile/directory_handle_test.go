//go:build unix

package privatefile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDirectoryHandleCASConcurrentAndRejectedPreparationKeepsOriginal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	d, err := OpenDirectory(root, "workspace/scripts", true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	const original = "original"
	if _, err = d.Replace(ctx, "file", strings.NewReader(original), 100, func(f *os.File) error {
		if f != nil {
			t.Error("new file existed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(original))
	expected := hex.EncodeToString(digest[:])
	var successes atomic.Int32
	var wg sync.WaitGroup
	check := func(f *os.File) error {
		if f == nil {
			return errors.New("missing")
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != expected {
			return errors.New("conflict")
		}
		return nil
	}
	for range 12 {
		wg.Go(func() {
			if _, err := d.Replace(ctx, "file", strings.NewReader("new"), 100, check); err == nil {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("CAS winners", successes.Load())
	}
	for _, input := range []string{strings.Repeat("x", 101), "denied"} {
		if _, err = d.Replace(ctx, "file", strings.NewReader(input), 100, func(*os.File) error { return errors.New("revoked") }); err == nil {
			t.Fatal("failed replacement accepted")
		}
	}
	f, err := d.Open("file", 100)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	f.Close()
	if string(data) != "new" {
		t.Fatal("original changed on failed preparation")
	}
	names, err := d.Names()
	if err != nil || len(names) != 1 || names[0] != "file" {
		t.Fatal("temporary left behind", names, err)
	}
}

func TestDirectoryHandleRejectsLinksSpecialFilesAndTraversal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "original"), []byte("keep"), 0600)
	os.Symlink(outside, filepath.Join(root, "link"))
	for _, path := range []string{"../outside", "link/child", "/absolute", "a//b"} {
		if d, err := OpenDirectory(root, path, true); err == nil {
			d.Close()
			t.Fatal("unsafe directory opened", path)
		}
	}
	d, err := OpenDirectory(root, "files", true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	os.Symlink(filepath.Join(outside, "original"), filepath.Join(root, "files", "linked"))
	if _, err = d.Open("linked", 100); err == nil {
		t.Fatal("linked file opened")
	}
	if _, err = d.Replace(context.Background(), "linked", strings.NewReader("changed"), 100, func(*os.File) error { return nil }); err == nil {
		t.Fatal("linked file replaced")
	}
	if _, err = d.Open("../outside", 100); err == nil {
		t.Fatal("path escaped")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = d.Replace(cancelled, "cancelled", strings.NewReader("no"), 100, func(*os.File) error { return nil }); err == nil {
		t.Fatal("cancelled write committed")
	}
	data, _ := os.ReadFile(filepath.Join(outside, "original"))
	if string(data) != "keep" {
		t.Fatal("external original changed")
	}
}
