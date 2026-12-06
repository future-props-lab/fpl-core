package sourcebusiness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func treeFixture(t *testing.T) (TreeContract, TreeRequest) {
	t.Helper()
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(base, 0700)
	snapshot := filepath.Join(base, "frozen")
	source := filepath.Join(snapshot, "provider")
	if e = os.MkdirAll(filepath.Join(source, "account"), 0700); e != nil {
		t.Fatal(e)
	}
	files := map[string]any{}
	for path, body := range map[string][]byte{"provider/service.db": []byte("opaque original database"), "provider/account/input.bin": {0, 255, 1}, "provider/empty": {}, "provider/.service.lock": {}} {
		pathOnDisk := filepath.Join(snapshot, path)
		if e = os.WriteFile(pathOnDisk, body, 0400); e != nil {
			t.Fatal(e)
		}
		f := evidence(t, pathOnDisk)
		files[path] = map[string]any{"bytes": f.Bytes, "sha256": f.SHA256, "mode": 0600}
	}
	raw, _ := json.Marshal(map[string]any{"files": files, "symlinks": map[string]string{"provider/tool-link": "/unrelated/outside-target"}})
	manifest := filepath.Join(base, "manifest.json")
	os.WriteFile(manifest, raw, 0600)
	os.Chmod(filepath.Join(source, "account"), 0500)
	os.Chmod(source, 0500)
	os.Chmod(snapshot, 0500)
	t.Cleanup(func() {
		filepath.WalkDir(snapshot, func(p string, d os.DirEntry, e error) error {
			if e == nil && d.IsDir() {
				os.Chmod(p, 0700)
			}
			return nil
		})
	})
	return TreeContract{Provider: "synthetic-provider", SourceRevision: strings.Repeat("a", 40), RootRelative: "provider", Exclude: []string{".service.lock"}, MaximumFiles: 100, MaximumBytes: 4096, MaximumFileBytes: 2048}, TreeRequest{SnapshotRoot: snapshot, Manifest: evidence(t, manifest), Destination: filepath.Join(base, "archive")}
}
func TestTreeArchivePreservesOpaqueFilesZeroBytesAndInertSymlinkFacts(t *testing.T) {
	c, q := treeFixture(t)
	ctx := context.Background()
	receipt, e := PreserveTree(ctx, c, q)
	if e != nil {
		t.Fatal(e)
	}
	if receipt.State != "preserved_only" || receipt.Files != 3 || receipt.Symlinks != 1 {
		t.Fatal("archive closure", receipt)
	}
	retry, e := PreserveTree(ctx, c, q)
	if e != nil || receipt != retry {
		t.Fatal("exact archive restart", e)
	}
	body, e := os.ReadFile(filepath.Join(q.Destination, "files/account/input.bin"))
	if e != nil || string(body) != string([]byte{0, 255, 1}) {
		t.Fatal("opaque bytes changed")
	}
	if _, e = os.Lstat(filepath.Join(q.Destination, "files/tool-link")); !os.IsNotExist(e) {
		t.Fatal("followed/activated archived symlink")
	}
	if _, e = os.Lstat(filepath.Join(q.Destination, "files/.service.lock")); !os.IsNotExist(e) {
		t.Fatal("copied service control state")
	}
	stat, e := os.Stat(filepath.Join(q.Destination, "files/service.db"))
	if e != nil || stat.Mode().Perm() != 0400 {
		t.Fatal("archived database writable")
	}
	os.WriteFile(filepath.Join(q.Destination, "files/unapproved"), []byte("extra"), 0400)
	if _, e = PreserveTree(ctx, c, q); e == nil {
		t.Fatal("unapproved archive contents adopted")
	}
}
func TestTreeArchiveFailureRetainsPartialEvidenceAndNeverReportsCompletion(t *testing.T) {
	c, q := treeFixture(t)
	// Approve a manifest whose declared digest does not match one actual file.
	raw, e := os.ReadFile(q.Manifest.Path)
	if e != nil {
		t.Fatal(e)
	}
	var m map[string]any
	json.Unmarshal(raw, &m)
	file := m["files"].(map[string]any)["provider/account/input.bin"].(map[string]any)
	file["sha256"] = strings.Repeat("b", 64)
	raw, _ = json.Marshal(m)
	os.WriteFile(q.Manifest.Path, raw, 0600)
	q.Manifest = evidence(t, q.Manifest.Path)
	if _, e = PreserveTree(context.Background(), c, q); e == nil {
		t.Fatal("wrong source bytes accepted")
	}
	if _, e = os.Stat(filepath.Join(q.Destination, "intent.json")); e != nil {
		t.Fatal("lost interrupted intent")
	}
	if _, e = os.Lstat(filepath.Join(q.Destination, "receipt.json")); !os.IsNotExist(e) {
		t.Fatal("partial archive reported complete")
	}
	if _, e = PreserveTree(context.Background(), c, q); e == nil {
		t.Fatal("partial destination adopted")
	}
}
func TestTreeArchiveBoundsAndCancellationFailBeforePublication(t *testing.T) {
	c, q := treeFixture(t)
	small := c
	small.MaximumBytes = 1
	if _, e := PreserveTree(context.Background(), small, q); e == nil {
		t.Fatal("archive byte limit ignored")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := PreserveTree(ctx, c, q); !errors.Is(e, context.Canceled) {
		t.Fatal("cancellation lost", e)
	}
	if _, e := os.Lstat(q.Destination); !os.IsNotExist(e) {
		t.Fatal("invalid archive published destination")
	}
}
