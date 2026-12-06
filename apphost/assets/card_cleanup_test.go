package assets

import (
	"context"
	"errors"
	"testing"
)

func TestVisualCardCleanupRetainsForeignChangedAndReferencedFiles(t *testing.T) {
	ctx := context.Background()
	s, db, _ := assetFixture(t)
	s.policies["visual"] = selectedProjectPolicy{}
	fresh := func(context.Context) error { return nil }
	if _, e := db.Exec(`UPDATE visual_assets SET video_editor_project_id='video' WHERE id='audio-next'`); e != nil {
		t.Fatal(e)
	}
	for _, test := range []struct {
		id, owner string
		revision  int64
		status    string
	}{
		{"audio-next", "owner", 0, "skipped"}, {"audio", "owner", 7, "skipped"}, {"foreign", "owner", 0, "deleted"},
	} {
		out, e := s.RemoveVisualCardFile(ctx, test.owner, test.id, test.revision, fresh)
		if e != nil || out.Status != test.status {
			t.Fatal(test, out, e)
		}
	}
	if count(t, db, "SELECT count(*) FROM visual_assets") != 4 || count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("retained original was scheduled")
	}
	pin, e := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("keep-pin", -1, "audio"))
	if e != nil {
		t.Fatal(e)
	}
	out, e := s.RemoveVisualCardFile(ctx, "owner", "audio", 0, fresh)
	if e != nil || out.Status != "skipped" {
		t.Fatal(out, e)
	}
	if _, e = s.AbortReferences(ctx, "owner", "annotation", pin.IntentID); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		out, e = s.RemoveVisualCardFile(ctx, "owner", "audio", 0, fresh)
		if e != nil || out.Status != "deleted" {
			t.Fatal(out, e)
		}
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 1 {
		t.Fatal("retry scheduled duplicate deletion")
	}
	if _, e = s.Describe(ctx, "other-owner", "foreign"); e != nil {
		t.Fatal("foreign original removed", e)
	}
}
func TestVisualCardCleanupFreshnessAndUnknownCommitNeverAcknowledge(t *testing.T) {
	ctx := context.Background()
	s, db, _ := assetFixture(t)
	if _, e := s.RemoveVisualCardFile(ctx, "owner", "audio", 0, func(context.Context) error { return nil }); e == nil {
		t.Fatal("undeclared provider")
	}
	s.policies["visual"] = selectedProjectPolicy{}
	calls := 0
	fresh := func(context.Context) error {
		calls++
		if calls == 3 {
			return errors.New("revoked")
		}
		return nil
	}
	if _, e := s.RemoveVisualCardFile(ctx, "owner", "audio", 0, fresh); e == nil {
		t.Fatal("revoked cleanup acknowledged")
	}
	if _, e := s.Describe(ctx, "owner", "audio"); e != nil {
		t.Fatal("revoked transaction committed", e)
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("revoked journal leaked")
	}
	if _, e := db.Exec(`CREATE TRIGGER reject_cleanup BEFORE DELETE ON visual_assets BEGIN SELECT RAISE(ABORT,'stop');END`); e != nil {
		t.Fatal(e)
	}
	out, e := s.RemoveVisualCardFile(ctx, "owner", "audio", 0, func(context.Context) error { return nil })
	if e == nil || out.Status != "" {
		t.Fatal("failed cleanup acknowledged", out, e)
	}
	if count(t, db, "SELECT count(*) FROM asset_file_deletions") != 0 {
		t.Fatal("rollback journal leaked")
	}
}
func TestVisualCardCleanupKeepsImportedBytesInCustody(t *testing.T) {
	ctx := context.Background()
	s, db, _ := assetFixture(t)
	s.policies["visual"] = selectedProjectPolicy{}
	if _, e := db.Exec(`UPDATE visual_assets SET storage_version=? WHERE id='audio'`, ImportedStorageVersion); e != nil {
		t.Fatal(e)
	}
	out, e := s.RemoveVisualCardFile(ctx, "owner", "audio", 0, func(context.Context) error { return nil })
	if e != nil || out.Status != "deleted" {
		t.Fatal(out, e)
	}
	n, e := s.CleanupOnce(ctx, 1)
	if e != nil || n != 1 {
		t.Fatal("imported receipt tried local unlink", n, e)
	}
}
