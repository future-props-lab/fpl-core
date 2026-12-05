package privatefile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPublishDirectoryDoesNotReplaceExistingEmptyDirectoryOrFile(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("exclusive rename unsupported")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	source := filepath.Join(root, "prepared")
	os.Mkdir(source, 0700)
	os.WriteFile(filepath.Join(source, "private"), []byte("synthetic"), 0600)
	target := filepath.Join(root, "target")
	os.Mkdir(target, 0700)
	before, _ := os.Stat(target)
	if err := PublishDirectory(source, target); err == nil {
		t.Fatal("replaced existing empty directory")
	}
	after, _ := os.Stat(target)
	if !os.SameFile(before, after) {
		t.Fatal("destination inode replaced")
	}
	os.Remove(target)
	os.WriteFile(target, []byte("keep-original"), 0600)
	if err := PublishDirectory(source, target); err == nil {
		t.Fatal("replaced existing file")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "keep-original" {
		t.Fatal("original file changed")
	}
	os.Remove(target)
	if err := PublishDirectory(source, target); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(target, "private"))
	if string(data) != "synthetic" {
		t.Fatal("prepared data lost")
	}
}
func TestConcurrentPublicationHasOneWinner(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("exclusive rename unsupported")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	target := filepath.Join(root, "target")
	results := make(chan error, 16)
	for i := range 16 {
		source := filepath.Join(root, fmt.Sprint(i))
		os.Mkdir(source, 0700)
		os.WriteFile(filepath.Join(source, "owner"), []byte(fmt.Sprint(i)), 0600)
		go func() { results <- PublishDirectory(source, target) }()
	}
	winners := 0
	for range 16 {
		if err := <-results; err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatal("publication winner count", winners)
	}
	if data, err := os.ReadFile(filepath.Join(target, "owner")); err != nil || len(data) == 0 {
		t.Fatal("winning data missing", err)
	}
}
