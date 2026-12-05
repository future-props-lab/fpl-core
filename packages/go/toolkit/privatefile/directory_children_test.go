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
	"sync/atomic"
	"testing"
)

func TestHeldChildPublishAndCleanupStayInOriginalParentAfterAncestorSwap(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	ctx := context.Background()
	parent, err := OpenDirectory(root, "parent", true)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	stage, err := parent.Child("stage", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stage.Replace(ctx, "data", strings.NewReader("owned"), 100, func(*os.File) error { return nil }); err != nil {
		t.Fatal(err)
	}
	stage.Close()
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(outside, "keep"), []byte("external"), 0600)
	if err = os.Rename(filepath.Join(root, "parent"), filepath.Join(root, "held")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(root, "parent")); err != nil {
		t.Fatal(err)
	}
	if err = parent.PublishDirectory(ctx, "stage", "published", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	child, err := parent.Child("published", false)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	f, err := child.Open("data", 100)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	f.Close()
	if string(data) != "owned" {
		t.Fatal(string(data))
	}
	if _, err = os.Stat(filepath.Join(outside, "published")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("escaped publication", err)
	}
	if err = os.Symlink(outside, filepath.Join(root, "held", "published", "link")); err != nil {
		t.Fatal(err)
	}
	if err = parent.RemoveDirectory(ctx, "published"); err != nil {
		t.Fatal(err)
	}
	if err = parent.RemoveDirectory(ctx, "published"); err != nil {
		t.Fatal("cleanup retry", err)
	}
	data, err = os.ReadFile(filepath.Join(outside, "keep"))
	if err != nil || string(data) != "external" {
		t.Fatal("followed cleanup link", err)
	}
}
func TestChildPublicationExcludesExistingTargetAndChecksCancellation(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	parent, _ := OpenDirectory(root, "parent", true)
	defer parent.Close()
	ctx := context.Background()
	a, _ := parent.Child("a", true)
	a.Close()
	b, _ := parent.Child("b", true)
	b.Close()
	if err := parent.PublishDirectory(ctx, "a", "b", func() error { return nil }); err == nil {
		t.Fatal("replaced existing empty target")
	}
	if err := parent.PublishDirectory(ctx, "a", "denied", func() error { return errors.New("revoked") }); err == nil {
		t.Fatal("late denied publication succeeded")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := parent.PublishDirectory(cancelled, "a", "cancelled", func() error { return nil }); err == nil {
		t.Fatal("cancelled publish")
	}
	if err := parent.RemoveDirectory(cancelled, "a"); err == nil {
		t.Fatal("cancelled cleanup")
	}
	os.Symlink(filepath.Join(root, "parent", "a"), filepath.Join(root, "parent", "link"))
	for _, name := range []string{"..", "../a", "/a", "link"} {
		if d, err := parent.Child(name, false); err == nil {
			d.Close()
			t.Fatal("unsafe child", name)
		}
	}
	if err := parent.PublishDirectory(ctx, "link", "unsafe", func() error { return nil }); err == nil {
		t.Fatal("published link")
	}
	if err := parent.RemoveDirectory(ctx, "link"); err == nil {
		t.Fatal("removed linked child target")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := parent.PublishDirectory(ctx, "a", "winner", func() error { return nil }); err == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("exclusive publication winners", wins.Load())
	}
}
