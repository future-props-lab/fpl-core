package resources

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func libraryFixture(t testing.TB) (*Library, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	s, err := taskstore.Initialize(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	l, err := Initialize(root, s)
	if err != nil {
		t.Fatal(err)
	}
	return l, root
}
func TestImmutableReceiptsAndIntegrity(t *testing.T) {
	l, _ := libraryFixture(t)
	ctx := context.Background()
	r, err := l.Put(ctx, strings.NewReader("synthetic-data"), "../example.txt", "text/plain", "core", "stable-id")
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "example.txt" || r.ByteSize != 14 {
		t.Fatal(r)
	}
	repeated, err := l.Put(ctx, strings.NewReader("synthetic-data"), "example.txt", "text/plain", "core", r.ID)
	if err != nil || repeated != r {
		t.Fatal("same upload did not reuse immutable receipt", err)
	}
	if _, err := l.Put(ctx, strings.NewReader("different"), "example.txt", "text/plain", "core", r.ID); err == nil {
		t.Fatal("receipt ID replaced existing resource")
	}
	f, got, err := l.Content(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(data) != "synthetic-data" || got != r {
		t.Fatal("content mismatch", err)
	}
	if err := os.WriteFile(filepath.Join(l.root, r.SHA256), []byte("modified bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, _, err := l.Content(ctx, r.ID); err == nil {
		f.Close()
		t.Fatal("modified artifact served")
	}
}
func TestResourceRootsAndSymlinks(t *testing.T) {
	l, root := libraryFixture(t)
	ctx := context.Background()
	r, err := l.Put(ctx, strings.NewReader("bytes"), "example.txt", "text/plain", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(l.root, r.SHA256)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "outside")
	if err := os.WriteFile(target, []byte("bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if f, _, err := l.Content(ctx, r.ID); err == nil {
		f.Close()
		t.Fatal("symlink artifact served")
	}
	if _, err := l.Put(ctx, strings.NewReader("bytes"), "example.txt", "text/plain\r\nX-Fake: yes", "core", ""); err == nil {
		t.Fatal("invalid MIME accepted")
	}
	if _, err := Open(filepath.Join(root, "missing"), l.store); err == nil {
		t.Fatal("missing resource storage accepted")
	}
}

func TestVerifiedMigrationRejectsAlteredBytes(t *testing.T) {
	ctx := context.Background()
	source, _ := libraryFixture(t)
	target, _ := libraryFixture(t)
	metadata, err := source.Put(ctx, strings.NewReader("original"), "sample.txt", "text/plain", "core", "migration-resource")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = target.ImportVerified(ctx, strings.NewReader("modified"), metadata); err == nil {
		t.Fatal("changed original accepted")
	}
	copied, err := target.ImportVerified(ctx, strings.NewReader("original"), metadata)
	if err != nil || copied.SHA256 != metadata.SHA256 || copied.ID != metadata.ID {
		t.Fatal("verified resource not retained", err)
	}
}
