package assets

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestLibraryMetadataEditsAreScopedAndPreserveOriginalContent(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	list, err := store.Library(ctx, "owner", LibraryQuery{})
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	if _, err := store.PatchLibraryFile(ctx, "other-owner", "audio", FilePatch{Expected: new(int64), DisplayName: ptr("stolen")}); err == nil {
		t.Fatal("foreign file edited")
	}
	if _, err := store.PatchLibraryFile(ctx, "owner", "private", FilePatch{Expected: new(int64), DisplayName: ptr("bypass project")}); err == nil {
		t.Fatal("private project management bypassed")
	}
	folder, err := store.CreateLibraryFolder(ctx, "owner", "Audio", nil)
	if err != nil {
		t.Fatal(err)
	}
	value, err := store.PatchLibraryFile(ctx, "owner", "audio", FilePatch{Expected: new(int64), DisplayName: ptr(" Renamed.WAV "), FolderID: &folder.ID})
	if err != nil {
		t.Fatal(err)
	}
	if value.DisplayName != "Renamed" || value.Revision != 1 || value.FolderID == nil || *value.FolderID != folder.ID {
		t.Fatal(value)
	}
	var key string
	if err := db.QueryRow("SELECT storage_key FROM visual_assets WHERE id='audio'").Scan(&key); err != nil || key != "blob-audio" {
		t.Fatal("original storage replaced", key, err)
	}
	if _, err := store.PatchLibraryFile(ctx, "owner", "audio", FilePatch{Expected: new(int64), DisplayName: ptr("stale")}); err == nil {
		t.Fatal("stale revision accepted")
	}
	list, err = store.Library(ctx, "owner", LibraryQuery{FolderID: &folder.ID})
	if err != nil || len(list) != 1 || list[0].ID != "audio" {
		t.Fatal(list, err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "blob-audio") || strings.Contains(string(raw), "owner_user_id") || strings.Contains(string(raw), "storage_key") {
		t.Fatal("private storage leaked")
	}
	if _, err := store.Library(ctx, "other-owner", LibraryQuery{FolderID: &folder.ID}); err == nil {
		t.Fatal("foreign folder accessible")
	}
}
func ptr(s string) *string { return &s }
func TestFoldersRejectCyclesDepthAndConcurrentDuplicateNames(t *testing.T) {
	store, _, _ := assetFixture(t)
	ctx := context.Background()
	var group sync.WaitGroup
	ids := make(chan string, 16)
	for range 16 {
		group.Go(func() {
			folder, err := store.CreateLibraryFolder(ctx, "owner", "Concurrent", nil)
			if err == nil {
				ids <- folder.ID
			}
		})
	}
	group.Wait()
	close(ids)
	if len(ids) != 1 {
		t.Fatal("duplicate sibling folders created", len(ids))
	}
	root, err := store.CreateLibraryFolder(ctx, "owner", "Root", nil)
	if err != nil {
		t.Fatal(err)
	}
	last := root
	for i := range 4 {
		last, err = store.CreateLibraryFolder(ctx, "owner", strings.Repeat("x", i+1), &last.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateLibraryFolder(ctx, "owner", "too deep", &last.ID); err == nil {
		t.Fatal("sixth folder level accepted")
	}
	if _, err := store.PatchLibraryFolder(ctx, "owner", root.ID, FolderPatch{Expected: new(int64), ParentID: &last.ID}); err == nil {
		t.Fatal("folder cycle accepted")
	}
	target, err := store.CreateLibraryFolder(ctx, "owner", "target", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PatchLibraryFolder(ctx, "owner", root.ID, FolderPatch{Expected: new(int64), ParentID: &target.ID}); err == nil {
		t.Fatal("subtree maximum depth ignored")
	}
	moved, err := store.PatchLibraryFolder(ctx, "owner", last.ID, FolderPatch{Expected: new(int64), Root: true})
	if err != nil || moved.ParentID != nil || moved.Revision != 1 {
		t.Fatal(moved, err)
	}
	if _, err := store.PatchLibraryFolder(ctx, "owner", last.ID, FolderPatch{Expected: new(int64), Name: ptr("stale")}); err == nil {
		t.Fatal("stale folder change accepted")
	}
	if _, err := store.PatchLibraryFolder(ctx, "other-owner", last.ID, FolderPatch{Expected: new(int64), Name: ptr("foreign")}); err == nil {
		t.Fatal("cross owner folder edited")
	}
	folders, err := store.Folders(ctx, "other-owner")
	if err != nil || len(folders) != 0 {
		t.Fatal("cross owner folder list", folders, err)
	}
}
