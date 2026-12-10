package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func skillUploadZIP(t *testing.T, name, description, body string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for p, v := range map[string]string{"package/SKILL.md": "---\nname: " + name + "\ndescription: " + description + "\n---\n# content\n", "package/docs/说明.txt": body} {
		w, err := z.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func uploadSkill(t *testing.T, s *Store, q protocol.SkillUploadMetadata, archive []byte) map[string]any {
	t.Helper()
	out, err := (integrations.SkillUploads{Repository: s}).Upload(context.Background(), q, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err = json.Unmarshal(out, &row); err != nil {
		t.Fatal(err)
	}
	return row
}
func TestSkillUploadCreatesOwnedImmutableVersionsAndRetainsOriginalsAcrossRestart(t *testing.T) {
	s, _, _ := configurationFixture(t)
	ctx := context.Background()
	first := skillUploadZIP(t, "Native skill", "First description", "第一版正文")
	row := uploadSkill(t, s, protocol.SkillUploadMetadata{Enabled: true, Tags: []string{" 原标签 ", "原标签"}}, first)
	id := row["id"].(string)
	if row["default_version"] != "v1" || row["latest_version"] != "v1" || row["version_count"] != float64(1) || row["revision"] != float64(0) || row["status"] != "healthy" {
		t.Fatal(row)
	}
	zero := int64(0)
	second := skillUploadZIP(t, "Native skill", "Second description", "第二版正文")
	row = uploadSkill(t, s, protocol.SkillUploadMetadata{ID: id, ExpectedRevision: &zero}, second)
	if row["default_version"] != "v1" || row["latest_version"] != "v2" || row["version_count"] != float64(2) || row["revision"] != float64(1) || row["enabled"] != true || row["description"] != "Second description" || row["tags"].([]any)[0] != "原标签" {
		t.Fatal(row)
	}
	for version, want := range map[string]string{"v1": "第一版正文", "v2": "第二版正文"} {
		text, err := s.SkillText(ctx, id, version, "docs/说明.txt")
		if err != nil || text.Content != want {
			t.Fatal(version, text, err)
		}
	}
	if _, err := (integrations.SkillUploads{Repository: s}).Upload(ctx, protocol.SkillUploadMetadata{ID: id, ExpectedRevision: &zero}, bytes.NewReader(second), int64(len(second))); err == nil {
		t.Fatal("stale upload replayed")
	}
	if _, err := (integrations.SkillUploads{Repository: s}).Upload(ctx, protocol.SkillUploadMetadata{}, bytes.NewReader(first), int64(len(first))); err == nil {
		t.Fatal("duplicate name created")
	}
	root := s.root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if text, err := reopened.SkillText(ctx, id, "v2", "docs/说明.txt"); err != nil || text.Content != "第二版正文" {
		t.Fatal(text, err)
	}
}
func TestFailedSkillVersionPublicationRollsBackFactsAndRemovesOnlyNewVersion(t *testing.T) {
	s, _, _ := configurationFixture(t)
	ctx := context.Background()
	raw := skillUploadZIP(t, "Native skill", "Description", "Original")
	row := uploadSkill(t, s, protocol.SkillUploadMetadata{Enabled: true}, raw)
	id := row["id"].(string)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_skill_version BEFORE INSERT ON integration_skill_versions BEGIN SELECT RAISE(ABORT,'synthetic version failure'); END`); err != nil {
		t.Fatal(err)
	}
	expected := int64(0)
	_, err := (integrations.SkillUploads{Repository: s}).Upload(ctx, protocol.SkillUploadMetadata{ID: id, ExpectedRevision: &expected}, bytes.NewReader(raw), int64(len(raw)))
	if err == nil || !strings.Contains(err.Error(), "synthetic version failure") {
		t.Fatal(err)
	}
	current, err := s.Record(ctx, "skills", id)
	if err != nil || current["latest_version"] != "v1" || current["revision"] != int64(0) {
		t.Fatal("partial metadata committed", current, err)
	}
	if text, err := s.SkillText(ctx, id, "v1", "docs/说明.txt"); err != nil || text.Content != "Original" {
		t.Fatal("old version touched", text, err)
	}
	root := filepath.Join(s.root, "accounts/local-owner/integrations/skills", id)
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "v1" {
		t.Fatal("new version not cleaned", entries, err)
	}
}
func TestSkillUploadLateRevocationCleansPrivatePreparationAndConcurrentCASHasOneWinner(t *testing.T) {
	s, _, _ := configurationFixture(t)
	ctx := context.Background()
	raw := skillUploadZIP(t, "Native skill", "Description", "Original")
	checks := 0
	service := integrations.SkillUploads{Repository: s, Authorize: func(context.Context) error {
		checks++
		if checks > 1 {
			return fault.New(403, "revoked", "synthetic revoked")
		}
		return nil
	}}
	if _, err := service.Upload(ctx, protocol.SkillUploadMetadata{}, bytes.NewReader(raw), int64(len(raw))); err == nil {
		t.Fatal("late revoked upload committed")
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM integration_skills`).Scan(&count); err != nil || count != 0 {
		t.Fatal("revoked facts created", count, err)
	}
	stages, _ := filepath.Glob(filepath.Join(s.root, "accounts/local-owner/integrations/skills/*/.go-stage-*"))
	if len(stages) != 0 {
		t.Fatal("revoked staging retained", stages)
	}
	row := uploadSkill(t, s, protocol.SkillUploadMetadata{Enabled: true}, raw)
	id := row["id"].(string)
	zero := int64(0)
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := (integrations.SkillUploads{Repository: s}).Upload(ctx, protocol.SkillUploadMetadata{ID: id, ExpectedRevision: &zero}, bytes.NewReader(raw), int64(len(raw)))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			var problem *fault.Error
			if !errors.As(err, &problem) || problem.Status != 409 {
				t.Fatal("unexpected concurrent failure", err)
			}
		}
	}
	if success != 1 {
		t.Fatal("concurrent winners", success)
	}
}
