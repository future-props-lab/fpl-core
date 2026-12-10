package assistant

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestWorkspaceFilesCASListingBinaryOwnershipAndDelete(t *testing.T) {
	s, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	list, err := r.FileList(ctx, c.ID)
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	file, err := r.WriteFile(ctx, c.ID, "scripts", "正文.txt", strings.NewReader("原正文"), "")
	if err != nil {
		t.Fatal(err)
	}
	var success atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, e := r.WriteFile(ctx, c.ID, "scripts", "正文.txt", strings.NewReader("新正文"), file.SHA256); e == nil {
				success.Add(1)
			}
		})
	}
	wg.Wait()
	if success.Load() != 1 {
		t.Fatal("file CAS winners", success.Load())
	}
	current, info, err := r.OpenFile(ctx, c.ID, "scripts", "正文.txt")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(current)
	current.Close()
	if string(body) != "新正文" || info.SHA256 == file.SHA256 {
		t.Fatal(string(body), info)
	}
	os.Mkdir(filepath.Join(root, "workspaces", c.ID, "scripts", "nested"), 0700)
	out := t.TempDir()
	os.WriteFile(filepath.Join(out, "original"), []byte("external"), 0600)
	os.Symlink(filepath.Join(out, "original"), filepath.Join(root, "workspaces", c.ID, "scripts", "link"))
	list, err = r.FileList(ctx, c.ID)
	if err != nil || len(list) != 1 || list[0].Name != "正文.txt" {
		t.Fatal(list, err)
	}
	other, _ := s.Records("other", "other")
	_, err = other.FileList(ctx, c.ID)
	requireCode(t, err, "not_found")
	_, _, err = other.OpenFile(ctx, c.ID, "scripts", "正文.txt")
	requireCode(t, err, "not_found")
	_, err = other.WriteFile(ctx, c.ID, "scripts", "正文.txt", strings.NewReader("stolen"), info.SHA256)
	requireCode(t, err, "not_found")
	if err = r.Delete(ctx, c.ID, revision(0)); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "workspaces", c.ID)); !os.IsNotExist(err) {
		t.Fatal("files left after delete", err)
	}
	original, _ := os.ReadFile(filepath.Join(out, "original"))
	if string(original) != "external" {
		t.Fatal("outside content deleted")
	}
}

func TestWorkspaceFilesRejectTraversalImmutableImageBadCASAndLateRevocation(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	for _, pair := range [][2]string{{"other", "name"}, {"scripts", "../outside"}, {"scripts", ".amadeus-private"}, {"imports", "a\\b"}, {"outputs", ".fpl-incoming-hidden"}} {
		if _, err := r.WriteFile(ctx, c.ID, pair[0], pair[1], strings.NewReader("bad"), ""); err == nil {
			t.Fatal("unsafe file written", pair)
		}
	}
	_, err := r.WriteFile(ctx, c.ID, "outputs", "codex-00000000-0000-4000-8000-000000000000-0123456789abcdef0123.png", strings.NewReader("bad"), "")
	requireCode(t, err, "immutable_generated_image")
	_, err = r.WriteFile(ctx, c.ID, "scripts", "absent", strings.NewReader("bad"), strings.Repeat("a", 64))
	requireCode(t, err, "revision_conflict")
	var checks int
	revoked := r.WithAuthorization(func(context.Context) error {
		checks++
		if checks > 1 {
			return fault.New(403, "revoked", "revoked during preparation")
		}
		return nil
	})
	_, err = revoked.WriteFile(ctx, c.ID, "imports", "denied", strings.NewReader("private attachment"), "")
	requireCode(t, err, "revoked")
	if _, err = os.Stat(filepath.Join(root, "workspaces", c.ID, "imports", "denied")); !os.IsNotExist(err) {
		t.Fatal("late denied content committed")
	}
	entries, _ := os.ReadDir(filepath.Join(root, "workspaces", c.ID, "imports"))
	if len(entries) != 0 {
		t.Fatal("temporary attachment leaked")
	}
	for _, body := range []string{`{}`, `{"content":"x","owner_user_id":"other"}`, `{"content":"x","expected_sha256":null}`} {
		_, err = r.Invoke(ctx, "assistant.file-write", protocol.AssistantRequest{ConversationID: c.ID, FileKind: "scripts", FileName: "bad", Input: json.RawMessage(body)})
		requireCode(t, err, "validation")
	}
}

type endlessWorkFile struct{}

func (endlessWorkFile) Read(p []byte) (int, error) { clear(p); return len(p), nil }
func TestWorkspaceOversizeImportDoesNotPublishPartialFile(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	_, err := r.WriteFile(ctx, c.ID, "imports", "too-large", io.LimitReader(endlessWorkFile{}, MaxWorkFileBytes+1), "")
	requireCode(t, err, "file_too_large")
	names, err := os.ReadDir(filepath.Join(root, "workspaces", c.ID, "imports"))
	if err != nil || len(names) != 0 {
		t.Fatal("partial oversize attachment published", names, err)
	}
}
