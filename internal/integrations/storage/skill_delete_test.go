package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/skillarchive"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func deleteOwnedSkill(s *Store, id string, revision int64) error {
	raw, _ := json.Marshal(map[string]int64{"expected_revision": revision})
	_, err := (integrations.Configuration{Repository: s}).Mutate(context.Background(), "skills", "delete", id, raw)
	return err
}
func TestSkillDeleteHasExactCASAndDurableIdempotentCompletion(t *testing.T) {
	s, root, _ := seedSkillFiles(t)
	if err := deleteOwnedSkill(s, "skill", 1); err == nil {
		t.Fatal("stale deletion accepted")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("stale deletion touched files", err)
	}
	if err := deleteOwnedSkill(s, "foreign", 0); err == nil {
		t.Fatal("foreign deletion accepted")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- deleteOwnedSkill(s, "skill", 0) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal("same deletion was not idempotent", err)
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("owned versions remain", err)
	}
	if _, err := s.Record(context.Background(), "skills", "skill"); !missingSkill(err) {
		t.Fatal("record still exists", err)
	}
	var versions int
	if err := s.db.QueryRow(`SELECT count(*) FROM integration_skill_versions WHERE skill_id='skill'`).Scan(&versions); err != nil || versions != 0 {
		t.Fatal("version rows remain", versions, err)
	}
	receipt, err := s.readSkillCleanup("skill", 0)
	if err != nil || receipt == nil || receipt.State != "complete" {
		t.Fatal(receipt, err)
	}
	// A completed operation never silently deletes a restored identity.
	if _, err = s.db.Exec(`INSERT INTO integration_skills(id,owner_user_id,name,description,default_version,latest_version,tags,enabled,status,status_message,revision,created_at,updated_at) VALUES('skill','local-owner','Restored','Description','v1','v1','[]',1,'healthy','',0,'2026-02-01 00:00:00','2026-02-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "restored.txt")
	os.WriteFile(marker, []byte("restored untouched"), 0600)
	if err = deleteOwnedSkill(s, "skill", 0); err == nil {
		t.Fatal("old receipt deleted restored identity")
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("restored content touched", err)
	}
}
func TestSkillCleanupFailureKeepsOutsideFilesAndExplicitRetryRecoversAcrossRestart(t *testing.T) {
	s, root, _ := seedSkillFiles(t)
	parent := filepath.Dir(filepath.Dir(root))
	backup := parent + "-preserved"
	if err := os.Rename(parent, backup); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	marker := filepath.Join(outside, "private.txt")
	os.WriteFile(marker, []byte("outside untouched"), 0600)
	if err := os.Symlink(outside, parent); err != nil {
		t.Fatal(err)
	}
	err := deleteOwnedSkill(s, "skill", 0)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Code != "skill_cleanup_pending" {
		t.Fatal(err)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("outside content removed", err)
	}
	receipt, err := s.readSkillCleanup("skill", 0)
	if err != nil || receipt == nil || receipt.State != "pending" {
		t.Fatal(receipt, err)
	}
	if err = os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(backup, parent); err != nil {
		t.Fatal(err)
	}
	storeRoot := s.root
	s.Close()
	reopened, err := Open(context.Background(), storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = os.Stat(root); err != nil {
		t.Fatal("Open silently cleaned originals", err)
	}
	if err = deleteOwnedSkill(reopened, "skill", 0); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("explicit cleanup incomplete", err)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("outside content touched", err)
	}
}
func TestSkillDeleteWaitsForOwnedPreparationAndCanceledWaitDoesNotDelete(t *testing.T) {
	s, root, _ := seedSkillFiles(t)
	ctx := context.Background()
	raw := skillUploadZIP(t, "Owned Skill", "Prepared", "New")
	plan, err := skillarchive.Inspect(ctx, bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	prepared, err := s.PrepareSkill(ctx, protocol.SkillUploadMetadata{ID: "skill", ExpectedRevision: &zero}, plan)
	if err != nil {
		t.Fatal(err)
	}
	timeout, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err = s.deleteSkill(timeout, "skill", 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("deletion bypassed active preparation", err)
	}
	if _, err = os.Stat(root); err != nil {
		t.Fatal("waiting deletion touched originals")
	}
	if err = prepared.Close(); err != nil {
		t.Fatal(err)
	}
	if err = deleteOwnedSkill(s, "skill", 0); err != nil {
		t.Fatal(err)
	}
}

func TestSkillDeleteSQLFailureKeepsOriginalsAndMaxRevisionCanBeDeleted(t *testing.T) {
	s, root, _ := seedSkillFiles(t)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_skill_delete BEFORE DELETE ON integration_skills BEGIN SELECT RAISE(ABORT,'synthetic delete failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := deleteOwnedSkill(s, "skill", 0); err == nil {
		t.Fatal("failed SQL deletion acknowledged")
	}
	if _, err := s.Record(context.Background(), "skills", "skill"); err != nil {
		t.Fatal("metadata removed on rollback", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("SQL rollback touched originals", err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_skill_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE integration_skills SET revision=? WHERE id='skill'`, int64(math.MaxInt64)); err != nil {
		t.Fatal(err)
	}
	if err := deleteOwnedSkill(s, "skill", math.MaxInt64); err != nil {
		t.Fatal("deletion needlessly increments a revision", err)
	}
}
