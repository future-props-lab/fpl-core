package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

func TestSkillMetadataPreservesOmittedTagsAndActualVersionFiles(t *testing.T) {
	s, root, _ := seedSkillFiles(t)
	ctx := context.Background()
	service := integrations.Configuration{Repository: s}
	if _, err := s.db.Exec(`UPDATE integration_skills SET tags='["original"]' WHERE id='skill'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO integration_skill_versions(id,skill_id,version,name,description,storage_path,content_sha256,file_count,expanded_bytes,created_at) SELECT 'version2',skill_id,'v2',name,description,storage_path,content_sha256,file_count,expanded_bytes,created_at FROM integration_skill_versions WHERE id='version'`); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	call := func(raw string) map[string]any {
		t.Helper()
		out, err := service.Mutate(ctx, "skills", "update", "skill", json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if json.Unmarshal(out, &got) != nil {
			t.Fatal(string(out))
		}
		return got
	}
	got := call(`{"expected_revision":0,"enabled":false,"default_version":"v2"}`)
	if got["enabled"] != false || got["default_version"] != "v2" || got["revision"] != float64(1) || got["tags"].([]any)[0] != "original" || got["name"] != "Owned Skill" || got["status"] != "healthy" {
		t.Fatal(got)
	}
	got = call(`{"expected_revision":1,"enabled":true,"default_version":"v1","tags":[" 中文 ","中文",""]}`)
	if tags := got["tags"].([]any); len(tags) != 1 || tags[0] != "中文" {
		t.Fatal(got)
	}
	got = call(`{"expected_revision":2,"enabled":true,"default_version":"v1","tags":[]}`)
	if len(got["tags"].([]any)) != 0 {
		t.Fatal("explicit clear ignored")
	}
	after, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil || string(after) != string(original) {
		t.Fatal("metadata changed Skill files", err)
	}
	for _, raw := range []string{
		`{"expected_revision":2,"enabled":false,"default_version":"v1"}`,
		`{"expected_revision":3,"enabled":false,"default_version":"v99"}`,
		`{"expected_revision":3,"enabled":false,"default_version":"../v1"}`,
		`{"expected_revision":3,"default_version":"v1"}`,
		`{"expected_revision":3,"enabled":true,"default_version":"v1","tags":null}`,
	} {
		if _, err := service.Mutate(ctx, "skills", "update", "skill", json.RawMessage(raw)); err == nil {
			t.Fatal("invalid/stale metadata saved", raw)
		}
	}
	if _, err := service.Mutate(ctx, "skills", "update", "foreign", json.RawMessage(`{"expected_revision":0,"enabled":false,"default_version":"v1"}`)); err == nil {
		t.Fatal("foreign Skill updated")
	}
	if _, err := service.Mutate(ctx, "skills", "delete", "skill", json.RawMessage(`{"expected_revision":3}`)); err == nil {
		t.Fatal("unimplemented deletion advertised")
	}
	if _, err := service.Mutate(ctx, "skills", "create", "", json.RawMessage(`{}`)); err == nil {
		t.Fatal("unimplemented creation advertised")
	}
}

func TestConcurrentSkillMetadataCASHasOneWinnerAndRollsBackFailures(t *testing.T) {
	s, _, _ := seedSkillFiles(t)
	ctx := context.Background()
	service := integrations.Configuration{Repository: s}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.Mutate(ctx, "skills", "update", "skill", json.RawMessage(`{"expected_revision":0,"enabled":false,"default_version":"v1"}`))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("CAS winners", success)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_skill BEFORE UPDATE ON integration_skills BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	_, err := service.Mutate(ctx, "skills", "update", "skill", json.RawMessage(`{"expected_revision":1,"enabled":true,"default_version":"v1","tags":["changed"]}`))
	if err == nil || !strings.Contains(err.Error(), "synthetic failure") {
		t.Fatal(err)
	}
	current, err := s.Record(ctx, "skills", "skill")
	if err != nil || current["revision"] != int64(1) || current["enabled"] != false || len(current["tags"].([]any)) != 0 {
		t.Fatal("failed mutation persisted", current, err)
	}
}
