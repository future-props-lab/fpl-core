package assets

import (
	"context"
	"testing"
)

func TestProjectFileReadRequiresExactAccountAndSingleScope(t *testing.T) {
	s, db, _ := assetFixture(t)
	ctx := context.Background()
	files, err := s.ProjectFiles(ctx, "owner", "project", VisualProject)
	if err != nil || len(files) != 1 || files[0].ID != "private" {
		t.Fatal("owned original read", err)
	}
	for _, scope := range []ProjectScope{VideoProject, GalgameProject, MotionProject} {
		files, err := s.ProjectFiles(ctx, "owner", "project", scope)
		if err != nil || len(files) != 0 {
			t.Fatal("cross component original read", err)
		}
	}
	if files, err := s.ProjectFiles(ctx, "other-owner", "project", VisualProject); err != nil || len(files) != 0 {
		t.Fatal("cross account original read", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE visual_assets SET video_editor_project_id='project' WHERE id='private'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProjectFiles(ctx, "owner", "project", VideoProject); err == nil {
		t.Fatal("conflicting private scopes were silently accepted")
	}
}
