package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func assetFixture(t *testing.T) (*Store, *sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Apply(ctx, db, "assets", Migrations()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, asset := range []struct {
		id, owner, kind string
		project         any
	}{{"audio", "owner", "audio", nil}, {"audio-next", "owner", "audio", nil}, {"foreign", "other-owner", "audio", nil}, {"private", "owner", "audio", "project"}} {
		_, err := db.ExecContext(ctx, `INSERT INTO visual_assets(id,owner_user_id,project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,'test.wav','Test',?,2,?,'audio/wav',3,0,'2026-01-01 00:00:00','2026-01-01 00:00:00')`, asset.id, asset.owner, asset.project, "blob-"+asset.id, asset.kind)
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(ctx, db, root)
	if err != nil {
		t.Fatal(err)
	}
	return s, db, root
}
func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func change(id string, expected int64, assets ...string) ReferenceChange {
	return ReferenceChange{RequestID: id, Kind: "project", ResourceID: "project", Expected: expected, Assets: assets}
}
func TestConcurrentPrepareAndDurableCommitReceipts(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	input := change("create", -1, "audio")
	var wg sync.WaitGroup
	ids := make(chan string, 20)
	for range 20 {
		wg.Go(func() {
			r, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", input)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- r.IntentID
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && next != id {
			t.Fatal("duplicate prepared intent")
		}
		id = next
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_intents") != 1 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("duplicate reference mutation")
	}
	if _, err := db.Exec("DELETE FROM visual_assets WHERE id='audio'"); err == nil {
		t.Fatal("prepared original was deletable")
	}
	if _, err := s.CommitReferences(ctx, "other-owner", "annotation", id, 0, false); err == nil {
		t.Fatal("cross-owner intent settlement")
	}
	first, err := s.CommitReferences(ctx, "owner", "annotation", id, 0, false)
	if err != nil || first.State != "committed" {
		t.Fatal("source commit", err)
	}
	second, err := s.CommitReferences(ctx, "owner", "annotation", id, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if string(a) != string(b) {
		t.Fatal("lost acknowledgement did not replay original receipt")
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins") != 1 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("commit lost protection")
	}
	if _, err := s.AbortReferences(ctx, "owner", "annotation", id); err == nil {
		t.Fatal("committed mutation falsely aborted")
	}
	if _, err := s.CommitReferences(ctx, "owner", "annotation", id, 1, false); err == nil {
		t.Fatal("conflicting source receipt accepted")
	}
}
func TestUncertainPreparationSurvivesRestartAndJSONNull(t *testing.T) {
	s, db, root := assetFixture(t)
	ctx := context.Background()
	r, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("pending", -1, "audio"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE asset_reference_intents SET committed_result='null',aborted_result='null'"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(ctx, filepath.Join(root, "service.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err = New(ctx, db, root)
	if err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 {
		t.Fatal("unknown outcome protection expired at startup")
	}
	settled, err := s.CommitReferences(ctx, "owner", "annotation", r.IntentID, 0, false)
	if err != nil || settled.State != "committed" {
		t.Fatal("legacy JSON null treated as a settlement", err)
	}
}
func TestNewerSourceCommitSupersedesLateOutcome(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	initial, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("initial", -1, "audio"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "annotation", initial.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	old, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("older", 0, "audio-next"))
	if err != nil {
		t.Fatal(err)
	}
	newer, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("newer", 1, "audio"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "annotation", newer.IntentID, 2, false); err != nil {
		t.Fatal(err)
	}
	late, err := s.CommitReferences(ctx, "owner", "annotation", old.IntentID, 1, false)
	if err != nil || late.State != "superseded" || late.ResourceRevision == nil || *late.ResourceRevision != 2 {
		t.Fatal("late outcome overwrote current source protection", err)
	}
	if count(t, db, "SELECT count(*) FROM asset_reference_pins WHERE asset_id='audio'") != 1 || count(t, db, "SELECT count(*) FROM asset_reference_pins WHERE asset_id='audio-next'") != 0 {
		t.Fatal("superseded references became current")
	}
}
func TestScopeConflictsAndExplicitAbort(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	for _, id := range []string{"foreign", "private", "missing"} {
		if _, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("bad-"+id, -1, id)); err == nil {
			t.Fatal("unowned/private library asset accepted", id)
		}
	}
	r, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("one", -1, "audio"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("one", -1, "audio-next")); err == nil {
		t.Fatal("request ID reused for changed references")
	}
	if _, err := s.AbortReferences(ctx, "owner", "annotation", r.IntentID); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("proven source abort did not release its preparation")
	}
	if _, err := s.CommitReferences(ctx, "owner", "annotation", r.IntentID, 0, false); err == nil {
		t.Fatal("aborted source changed to committed")
	}
}
