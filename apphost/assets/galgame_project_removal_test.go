package assets

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func removalChange(request string, expected int64) ReferenceChange {
	flag := true
	return ReferenceChange{RequestID: request, Kind: "story", ResourceID: "story-project", Expected: expected, Assets: []string{}, ProjectRemoval: &flag}
}

func TestGalgameProjectRemovalWaitsForOpenUploadAndAbortedRemovalReopensScope(t *testing.T) {
	s, _, _ := assetFixture(t)
	ctx := context.Background()
	created, err := s.PrepareStoryReferences(ctx, "owner", storyChange("created", -1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", created.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reserveGalgameUpload(ctx, "owner", "story-project", strings.Repeat("a", 32), strings.Repeat("b", 64), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareGalgameProjectRemoval(ctx, "owner", removalChange("blocked", 0)); err == nil {
		t.Fatal("open receiver stage did not block deletion")
	}
	// No receiver I/O was ever started. Simulate exclusive restart recovery.
	if err := s.RecoverGalgameUploadsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.PrepareGalgameProjectRemoval(ctx, "owner", removalChange("abort", 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", r.IntentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StoryCatalog(ctx, "owner", "story-project", ""); err != nil {
		t.Fatal("known abort left project fenced", err)
	}
}
func TestGalgameProjectRemovalClearsOnlyOwnPinsAndJournalsOriginals(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	if _, err := db.Exec("UPDATE visual_assets SET galgame_project_id='story-project' WHERE id='audio-next'"); err != nil {
		t.Fatal(err)
	}
	story, err := s.PrepareStoryReferences(ctx, "owner", storyChange("created", -1, "audio", "audio-next"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", story.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	r, err := s.PrepareGalgameProjectRemoval(ctx, "owner", removalChange("delete", 0))
	if err != nil {
		t.Fatal(err)
	}
	if r.ProjectRemoval == nil || !*r.ProjectRemoval || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("project originals were not reserved")
	}
	if _, err := s.StoryCatalog(ctx, "owner", "story-project", ""); err == nil {
		t.Fatal("project removal fence did not block file publication")
	}
	if _, err := s.PrepareStoryReferences(ctx, "owner", storyChange("blocked", 0, "audio")); err == nil {
		t.Fatal("project removal fence allowed new story references")
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 1, false); err == nil {
		t.Fatal("non-delete outcome accepted")
	}
	first, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 1, true)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatal("project removal receipt changed", err)
	}
	if count(t, db, "SELECT count(*) FROM visual_assets WHERE id='audio'") != 1 || count(t, db, "SELECT count(*) FROM visual_assets WHERE id='audio-next'") != 0 || count(t, db, "SELECT count(*) FROM asset_reference_pins") != 0 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 || count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 {
		t.Fatal("project removal deleted library or lost cleanup accounting")
	}
	if _, err := s.StoryCatalog(ctx, "owner", "story-project", ""); err == nil {
		t.Fatal("deleted project returned a catalog")
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", r.IntentID); err == nil {
		t.Fatal("committed project deletion aborted")
	}
}
func TestGalgameProjectRemovalKeepsForeignUsesAndRestoresFenceOnAbort(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	if _, err := db.Exec("UPDATE visual_assets SET galgame_project_id='story-project' WHERE id='audio-next'"); err != nil {
		t.Fatal(err)
	}
	story, err := s.PrepareStoryReferences(ctx, "owner", storyChange("created", -1, "audio-next"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", story.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at) VALUES('other-consumer','owner','rendering','job','job',0,0,0,'2026-01-01')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES('other-consumer','audio-next','owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareGalgameProjectRemoval(ctx, "owner", removalChange("denied", 0)); err == nil {
		t.Fatal("other consumer's original was deletable")
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins") != 2 {
		t.Fatal("rejected removal changed committed protection")
	}
	if _, err := db.Exec("DELETE FROM asset_reference_pins WHERE reference_set_id='other-consumer'"); err != nil {
		t.Fatal(err)
	}
	r, err := s.PrepareGalgameProjectRemoval(ctx, "owner", removalChange("abort", 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", r.IntentID); err != nil {
		t.Fatal(err)
	}
	rows, err := s.StoryCatalog(ctx, "owner", "story-project", "")
	if err != nil || len(rows) != 1 {
		t.Fatal("known abort did not restore file scope", err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins") != 1 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("abort dropped saved story protection")
	}
	if _, err := s.PrepareGalgameProjectRemoval(ctx, "other-owner", removalChange("foreign", 0)); err == nil {
		t.Fatal("foreign project removal accepted")
	}
}
