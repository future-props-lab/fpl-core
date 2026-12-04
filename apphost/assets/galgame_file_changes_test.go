package assets

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
)

func TestGalgameFileChangesFenceDeletionAndKeepDurableReceipts(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	initial, err := s.PrepareStoryReferences(ctx, "owner", storyChange("created", -1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", initial.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE visual_assets SET galgame_project_id='story-project' WHERE id='audio-next'"); err != nil {
		t.Fatal(err)
	}
	name := "Generated name"
	change := ReferenceChange{RequestID: "rename-once", Kind: "file-name", ResourceID: "audio-next", Expected: 0, Assets: []string{}, FileMutation: &GalgameFileMutation{ProjectID: "story-project", DisplayName: &name}}
	var group sync.WaitGroup
	receipts := make(chan ReferenceReceipt, 8)
	for range 8 {
		group.Go(func() {
			r, err := s.PrepareGalgameFileMutation(ctx, "owner", change)
			if err != nil {
				t.Error(err)
				return
			}
			receipts <- r
		})
	}
	group.Wait()
	close(receipts)
	var prepared ReferenceReceipt
	for r := range receipts {
		if prepared.IntentID != "" && prepared.IntentID != r.IntentID {
			t.Fatal("duplicate file mutation")
		}
		prepared = r
	}
	if prepared.IntentID == "" || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("original was not reserved once")
	}
	original, err := s.Describe(ctx, "owner", "audio-next")
	if err != nil || original.Revision != 0 || original.DisplayName != "Test" {
		t.Fatal("preparation changed file", err)
	}
	// A pending rename permits story retention; only removal fences new references.
	story, err := s.PrepareStoryReferences(ctx, "owner", storyChange("use", 0, "audio-next"))
	if err != nil {
		t.Fatal(err)
	}
	committed, err := s.CommitReferences(ctx, "owner", "galgame", prepared.IntentID, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.CommitReferences(ctx, "owner", "galgame", prepared.IntentID, 1, false)
	if err != nil || !reflect.DeepEqual(committed, replay) {
		t.Fatal("rename receipt did not replay", err)
	}
	original, err = s.Describe(ctx, "owner", "audio-next")
	if err != nil || original.Revision != 1 || original.DisplayName != name {
		t.Fatal("rename did not commit original CAS", err)
	}
	removal := ReferenceChange{RequestID: "remove", Kind: "file-removal", ResourceID: "audio-next", Expected: 1, Assets: []string{}, FileMutation: &GalgameFileMutation{ProjectID: "story-project"}}
	if _, err := s.PrepareGalgameFileMutation(ctx, "owner", removal); err == nil {
		t.Fatal("prepared story original was deletable")
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", story.IntentID); err != nil {
		t.Fatal(err)
	}
	metadataOnly := change
	metadataOnly.RequestID = "metadata-only"
	metadataOnly.Expected = 1
	metadataOnly.FileMutation = &GalgameFileMutation{ProjectID: "story-project"}
	m, err := s.PrepareGalgameFileMutation(ctx, "owner", metadataOnly)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", m.IntentID, 2, false); err != nil {
		t.Fatal(err)
	}
	original, _ = s.Describe(ctx, "owner", "audio-next")
	if original.DisplayName != name || original.Revision != 2 {
		t.Fatal("metadata-only change lost label or version")
	}
	removal.Expected = 2
	r, err := s.PrepareGalgameFileMutation(ctx, "owner", removal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareStoryReferences(ctx, "owner", storyChange("blocked", 0, "audio-next")); err == nil {
		t.Fatal("removal fence allowed new story pin")
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 3, false); err == nil {
		t.Fatal("invalid deletion outcome accepted")
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("invalid outcome cleared original protection")
	}
	deleted, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 3, true)
	if err != nil || !reflect.DeepEqual(deleted, again) {
		t.Fatal("deletion receipt did not replay", err)
	}
	if _, err := s.Describe(ctx, "owner", "audio-next"); err == nil {
		t.Fatal("deleted metadata remained visible")
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 || count(t, db, "SELECT count(*) FROM asset_reference_pins") != 0 {
		t.Fatal("deletion journal or final pins incorrect")
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", r.IntentID); err == nil {
		t.Fatal("known deletion rewritten as abort")
	}
}

func TestGalgameFileMutationRollbackAndCorruptScopePreserveOriginal(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	r, err := s.PrepareStoryReferences(ctx, "owner", storyChange("created", -1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE visual_assets SET galgame_project_id='story-project' WHERE id='audio-next'"); err != nil {
		t.Fatal(err)
	}
	name := "Generated name"
	change := ReferenceChange{RequestID: "rename", Kind: "file-name", ResourceID: "audio-next", Expected: 0, Assets: []string{}, FileMutation: &GalgameFileMutation{ProjectID: "story-project", DisplayName: &name}}
	prepared, err := s.PrepareGalgameFileMutation(ctx, "owner", change)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER synthetic_file_failure BEFORE UPDATE ON visual_assets BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", prepared.IntentID, 1, false); err == nil {
		t.Fatal("failed file update returned success")
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 || count(t, db, "SELECT count(*) FROM visual_assets WHERE id='audio-next' AND revision=0 AND display_name='Test'") != 1 {
		t.Fatal("failed file update partially committed")
	}
	if _, err := db.Exec("DROP TRIGGER synthetic_file_failure"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE asset_reference_intents SET prepared_result=json_set(prepared_result,'$.galgame_file_mutation.display_name','Unexpected') WHERE id=?", prepared.IntentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", prepared.IntentID, 1, false); err == nil {
		t.Fatal("changed scope escaped digest check")
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", prepared.IntentID); err == nil {
		t.Fatal("corrupt scope protection was cleared")
	}
	raw, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE asset_reference_intents SET prepared_result=? WHERE id=?", string(raw), prepared.IntentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", prepared.IntentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", prepared.IntentID, 1, false); err == nil {
		t.Fatal("aborted file update committed")
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("known abort did not release reservation")
	}
	for _, owner := range []string{"other-owner", ""} {
		if _, err := s.PrepareGalgameFileMutation(ctx, owner, change); err == nil {
			t.Fatal("foreign mutation accepted")
		}
	}
	if _, err := s.PrepareStoryReferences(ctx, "owner", change); err == nil {
		t.Fatal("story policy accepted file mutation")
	}
	if _, err := s.PrepareLibraryReferences(ctx, "owner", "thought", change); err == nil {
		t.Fatal("library policy accepted project mutation")
	}
}
