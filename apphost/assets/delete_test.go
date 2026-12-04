package assets

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDeletionCannotReleasePreparedReferencesAndRecoversAfterRestart(t *testing.T) {
	store, db, root := assetFixture(t)
	ctx := context.Background()
	folder, err := store.CreateLibraryFolder(ctx, "owner", "cleanup", nil)
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.UploadLibrary(ctx, "owner", Upload{RequestID: "audio-upload", Filename: "audio.wav", MIME: "audio/wav", FolderID: &folder.ID, Data: []byte("RIFF0000WAVEsynthetic"), MaxBytes: 1000})
	if err != nil {
		t.Fatal(err)
	}
	asset, err := store.Describe(ctx, "owner", file.ID)
	if err != nil {
		t.Fatal(err)
	}
	path, err := store.path(asset)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := store.PrepareLibraryReferences(ctx, "owner", "annotation", ReferenceChange{RequestID: "prepared", Kind: "project", ResourceID: "project", Expected: -1, Assets: []string{file.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteLibraryFolder(ctx, "owner", folder.ID, 0); err == nil {
		t.Fatal("folder deletion released a prepared original")
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("failed deletion leaked a cleanup record")
	}
	if _, err := store.AbortReferences(ctx, "owner", "annotation", prepared.IntentID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteLibraryFile(ctx, "owner", file.ID, 2); err == nil {
		t.Fatal("stale delete accepted")
	}
	if err := store.DeleteLibraryFolder(ctx, "other-owner", folder.ID, 0); err == nil {
		t.Fatal("cross owner delete accepted")
	}
	if err := store.DeleteLibraryFolder(ctx, "owner", folder.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("original removed before committed cleanup", err)
	}
	reopened, err := New(ctx, db, root)
	if err != nil {
		t.Fatal(err)
	}
	completed, err := reopened.CleanupOnce(ctx, 100)
	if err != nil || completed != 1 {
		t.Fatal(completed, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("committed original not removed", err)
	}
	if n, err := reopened.CleanupOnce(ctx, 100); err != nil || n != 0 {
		t.Fatal("cleanup not idempotent", n, err)
	}
}
func TestDeletionRollbackLeavesOriginalAndNoCleanupOutcome(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	file, err := store.UploadLibrary(ctx, "owner", Upload{RequestID: "rollback", Filename: "note.txt", MIME: "text/plain", Data: []byte("keep original"), MaxBytes: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER reject_delete BEFORE DELETE ON visual_assets BEGIN SELECT RAISE(ABORT,'synthetic failure');END"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteLibraryFile(ctx, "owner", file.ID, 0); err == nil {
		t.Fatal("failed SQL deletion accepted")
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("rolled-back cleanup survived")
	}
	source, _, err := store.Content(ctx, "owner", file.ID)
	if err != nil {
		t.Fatal("rollback removed original", err)
	}
	source.Close()
}
func TestCleanupNeverUnlinksActiveFilesOrEscapesAccount(t *testing.T) {
	store, db, root := assetFixture(t)
	ctx := context.Background()
	file, err := store.UploadLibrary(ctx, "owner", Upload{RequestID: "active", Filename: "note.txt", MIME: "text/plain", Data: []byte("active original"), MaxBytes: 1000})
	if err != nil {
		t.Fatal(err)
	}
	asset, err := store.Describe(ctx, "owner", file.ID)
	if err != nil {
		t.Fatal(err)
	}
	queue := func(id string, snapshot removedAsset) {
		t.Helper()
		raw, _ := json.Marshal(snapshot)
		if _, err := db.Exec("INSERT INTO asset_file_deletions VALUES(?, 'owner', ?, ?, 'queued', '', '2026-01-01','2026-01-01')", id, id, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	queue("active", snapshot(asset))
	if n, err := store.CleanupOnce(ctx, 100); n != 0 || err == nil {
		t.Fatal("active original deleted", n, err)
	}
	source, _, err := store.Content(ctx, "owner", file.ID)
	if err != nil {
		t.Fatal(err)
	}
	source.Close()
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "retained")
	os.WriteFile(target, []byte("retained outside account"), 0600)
	account := filepath.Join(root, "accounts", "owner")
	if err := os.Symlink(outside, filepath.Join(account, "legacy-assets")); err != nil {
		t.Fatal(err)
	}
	queue("escaped", removedAsset{Owner: "owner", Key: "retained", Version: 1})
	if n, err := store.CleanupOnce(ctx, 100); n != 0 || err == nil {
		t.Fatal("symlink deletion accepted", n, err)
	}
	if content, err := os.ReadFile(target); err != nil || string(content) != "retained outside account" {
		t.Fatal("escaped cleanup touched another path", err)
	}
}
