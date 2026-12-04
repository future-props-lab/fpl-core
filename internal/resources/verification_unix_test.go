//go:build darwin || linux

package resources

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSpecialResourceFileCannotBlockContentOpen(t *testing.T) {
	l, _ := libraryFixture(t)
	resource, err := l.Put(context.Background(), bytes.NewBufferString("bytes"), "original.txt", "text/plain", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(l.root, resource.SHA256)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if file, _, err := l.Content(context.Background(), resource.ID); err == nil {
		file.Close()
		t.Fatal("special file returned as content")
	}
}
