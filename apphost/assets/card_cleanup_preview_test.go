package assets

import (
	"context"
	"errors"
	"testing"
)

func TestVisualCardPreviewIsReadOnlyAndChecksAllDeletionPins(t *testing.T) {
	ctx := context.Background()
	s, db, _ := assetFixture(t)
	s.policies["visual"] = selectedProjectPolicy{}
	fresh := func(context.Context) error { return nil }
	check := func(id, status string) {
		t.Helper()
		v, e := s.InspectVisualCardFile(ctx, "owner", id, fresh)
		if e != nil || v.Status != status {
			t.Fatal(v, e)
		}
	}
	check("audio", "ready")
	check("foreign", "deleted")
	pin, e := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("preview-pin", -1, "audio"))
	if e != nil {
		t.Fatal(e)
	}
	check("audio", "skipped")
	if _, e = s.AbortReferences(ctx, "owner", "annotation", pin.IntentID); e != nil {
		t.Fatal(e)
	}
	check("audio", "ready")
	if _, e = db.Exec(`UPDATE visual_assets SET video_editor_project_id='video' WHERE id='audio'`); e != nil {
		t.Fatal(e)
	}
	check("audio", "skipped")
	if count(t, db, "SELECT count(*) FROM visual_assets") != 4 || count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("preview changed originals or queued removal")
	}
	calls := 0
	_, e = s.InspectVisualCardFile(ctx, "owner", "audio", func(context.Context) error {
		calls++
		if calls == 2 {
			return errors.New("revoked")
		}
		return nil
	})
	if e == nil {
		t.Fatal("late authority loss accepted")
	}
}
