package assets

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func storyChange(request string, expected int64, ids ...string) ReferenceChange {
	current := append([]string{}, ids...)
	return ReferenceChange{RequestID: request, Kind: "story", ResourceID: "story-project", Expected: expected, Assets: ids, MetadataAssets: &current}
}
func TestStoryReferencesSeparateCurrentMetadataFromHistory(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	if _, err := db.Exec("UPDATE visual_assets SET galgame_project_id='story-project' WHERE id='audio-next'"); err != nil {
		t.Fatal(err)
	}
	c := storyChange("first", -1, "audio-next", "audio")
	current := []string{"audio-next"}
	c.MetadataAssets = &current
	r, err := s.PrepareStoryReferences(ctx, "owner", c)
	if err != nil {
		t.Fatal(err)
	}
	if r.Metadata == nil || len(*r.Metadata) != 1 || (*r.Metadata)[0].ID != "audio-next" {
		t.Fatal("metadata does not match current story", r)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "storage_key") || strings.Contains(string(raw), "owner_user_id") {
		t.Fatal("private metadata exposed")
	}
	current[0] = "changed"
	if (*r.Metadata)[0].ID != "audio-next" {
		t.Fatal("caller changed receipt")
	}
	c = storyChange("first", -1, "audio-next", "audio")
	current = []string{"audio-next"}
	c.MetadataAssets = &current
	prior, err := s.PreparedReference(ctx, "owner", "galgame", c)
	if err != nil || prior == nil || prior.IntentID != r.IntentID {
		t.Fatal("lost acknowledgement", err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins") != 2 {
		t.Fatal("historical file lost protection")
	}
	next := storyChange("second", 0, "audio")
	r, err = s.PrepareStoryReferences(ctx, "owner", next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", r.IntentID); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins") != 2 {
		t.Fatal("rollback released committed history")
	}
}
func TestStoryScopeAndUnsupportedCommandsFailBeforePinning(t *testing.T) {
	for _, tc := range []struct{ name, sql, id string }{
		{"foreign-owner", "", "foreign"}, {"visual-private", "", "private"},
		{"other-story", "UPDATE visual_assets SET galgame_project_id='different' WHERE id='audio'", "audio"},
		{"video-private", "UPDATE visual_assets SET video_editor_project_id='video' WHERE id='audio'", "audio"},
		{"motion-private", "UPDATE visual_assets SET motion_compositor_project_id='motion' WHERE id='audio'", "audio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, _ := assetFixture(t)
			if tc.sql != "" {
				if _, err := db.Exec(tc.sql); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.PrepareStoryReferences(context.Background(), "owner", storyChange("reject", -1, tc.id)); err == nil {
				t.Fatal("private file accepted")
			}
			if count(t, db, "SELECT count(*) FROM asset_reference_intents") != 0 || count(t, db, "SELECT count(*) FROM asset_reference_sets") != 0 {
				t.Fatal("failed policy mutated facts")
			}
		})
	}
	s, _, _ := assetFixture(t)
	ctx := context.Background()
	c := storyChange("bad", -1, "audio")
	if _, err := s.PrepareLibraryReferences(ctx, "owner", "galgame", c); err == nil {
		t.Fatal("library path accepted scoped policy")
	}
	c.MetadataAssets = nil
	if _, err := s.PrepareStoryReferences(ctx, "owner", c); err == nil {
		t.Fatal("missing metadata scope accepted")
	}
	c = storyChange("bad", -1, "audio")
	wrong := []string{"audio-next"}
	c.MetadataAssets = &wrong
	if _, err := s.PrepareStoryReferences(ctx, "owner", c); err == nil {
		t.Fatal("metadata outside retained set")
	}
	for _, raw := range []string{`{"galgame_project_removal":true}`, `{"carried_asset_ids":[]}`, `{"galgame_file_mutation":{"asset_id":"audio"}}`} {
		if _, err := ParseReferenceChange("galgame", json.RawMessage(raw)); err == nil {
			t.Fatal("unsupported command accepted")
		}
	}
	if _, err := ParseLibraryChange(json.RawMessage(`{"metadata_asset_ids":[]}`)); err == nil {
		t.Fatal("library parser lost policy boundary")
	}
}
func TestStoryRemovalFenceAndReceiptPolicyAreConservative(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	r, err := s.PrepareStoryReferences(ctx, "owner", storyChange("remove", -1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE asset_reference_intents SET prepared_result=json_set(prepared_result,'$.galgame_project_removal',json('true')) WHERE id=?", r.IntentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareStoryReferences(ctx, "owner", storyChange("blocked", -1, "audio")); err == nil {
		t.Fatal("project removal fence bypassed")
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 0, true); err == nil {
		t.Fatal("generic settlement executed unsupported removal")
	}
	if _, err := s.AbortReferences(ctx, "owner", "galgame", r.IntentID); err == nil {
		t.Fatal("generic settlement erased unsupported removal")
	}
}
func TestLibraryDigestStaysCompatibleWithFiveFieldProtocol(t *testing.T) {
	c := change("request", -1, "audio-next", "audio")
	digest, err := c.Digest()
	if err != nil {
		t.Fatal(err)
	}
	// Frozen public Python change_digest, sorted compact JSON, exclude_none=True.
	if digest != "6ead234168edcf33ea645f14bbc76e4eb9a1a873d79a72be765dc3751424203c" {
		t.Fatal(digest)
	}
}

func TestStoryInventoryExcludesOtherScopesAndUnrequestedLibrary(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	if _, err := db.Exec("UPDATE visual_assets SET galgame_project_id='project' WHERE id='audio-next'"); err != nil {
		t.Fatal(err)
	}
	initial := storyChange("scope", -1)
	initial.ResourceID = "project"
	r, err := s.PrepareStoryReferences(ctx, "owner", initial)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "galgame", r.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	files, err := s.StoryFiles(ctx, "owner", "project", []string{"foreign", "private", "audio"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatal("story scope", len(files))
	}
	c := storyChange("retain", 0, "audio")
	c.ResourceID = "project"
	if _, err := s.PrepareStoryReferences(ctx, "owner", c); err != nil {
		t.Fatal(err)
	}
	files, err = s.StoryFiles(ctx, "owner", "project", []string{"audio"})
	if err != nil || len(files) != 2 {
		t.Fatal("prepared story library original missing", err)
	}
	for _, a := range files {
		if a.ID != "audio" && a.ID != "audio-next" {
			t.Fatal("private scope exposed", a.ID)
		}
	}
	files, err = s.StoryFiles(ctx, "owner", "different", nil)
	if err == nil || len(files) != 0 {
		t.Fatal("unverified project scope was accepted", err)
	}
	files, err = s.StoryCatalog(ctx, "owner", "project", "%TeSt%")
	if err != nil || len(files) != 1 || files[0].ID != "audio-next" {
		t.Fatal("scoped catalog search", err)
	}
}
