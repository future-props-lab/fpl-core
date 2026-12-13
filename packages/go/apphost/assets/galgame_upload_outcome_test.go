package assets

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediatools"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestGalgameUploadRequiresEveryPublicationWrite(t *testing.T) {
	for name, target := range map[string]string{
		"stage":           "asset_galgame_upload_stages",
		"second original": "visual_assets WHEN NEW.original_filename='generated-b.json'",
		"receipt":         "asset_galgame_upload_receipts",
	} {
		t.Run(name, func(t *testing.T) {
			s, db, root := assetFixture(t)
			readyUploadScope(t, s)
			members, files := uploadInputs(t, "{}", "[]")
			if _, err := db.Exec("CREATE TRIGGER skip_insert BEFORE INSERT ON " + target + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			_, err := uploadBatch(s, t.Context(), "owner", "story-project", strings.Repeat("a", 32), members, files, 200<<20, mediatools.Tools{}, context.Context.Err)
			var problem *fault.Error
			if !errors.As(err, &problem) || problem.Status != 503 || problem.Code != "upload_unconfirmed" {
				t.Fatalf("unconfirmed %s: %v", name, err)
			}
			if count(t, db, "SELECT count(*) FROM visual_assets WHERE galgame_project_id='story-project'") != 0 || count(t, db, "SELECT count(*) FROM asset_galgame_upload_receipts") != 0 || count(t, db, "SELECT count(*) FROM asset_galgame_upload_stages WHERE state='open'") != 0 {
				t.Fatal("partial batch was persisted")
			}
			entries, err := os.ReadDir(filepath.Join(root, "accounts", "owner", "applications", "galgame-workshop", "projects", "story-project", "assets"))
			if err != nil || len(entries) != 0 {
				t.Fatal("staged files remain", entries, err)
			}
		})
	}
}

func TestGalgameRecoveryRequiresStageProgress(t *testing.T) {
	for _, operation := range []string{"DELETE", "UPDATE"} {
		t.Run(operation, func(t *testing.T) {
			s, db, _ := assetFixture(t)
			readyUploadScope(t, s)
			ctx := t.Context()
			members, files := uploadInputs(t, "{}")
			_, fp, err := GalgameManifest(members)
			if err != nil {
				t.Fatal(err)
			}
			req := strings.Repeat("b", 32)
			if _, err := db.Exec("CREATE TRIGGER skip_close BEFORE " + operation + " ON asset_galgame_upload_stages BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			if operation == "DELETE" {
				_, err = uploadBatch(s, ctx, "owner", "story-project", req, members, files, 200<<20, mediatools.Tools{}, context.Context.Err)
			} else {
				if _, err = s.reserveGalgameUpload(ctx, "owner", "story-project", req, fp, 1); err != nil {
					t.Fatal(err)
				}
				err = s.settleGalgameUpload(ctx, "owner", req)
			}
			var problem *fault.Error
			if !errors.As(err, &problem) || problem.Code != "upload_unconfirmed" || count(t, db, "SELECT count(*) FROM asset_galgame_upload_stages WHERE state='open'") != 1 {
				t.Fatal("missing transition reported success", err)
			}
			if _, err := db.Exec("DROP TRIGGER skip_close"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.RecoverGalgameUploadsExclusive(ctx); err != nil {
					t.Fatal(err)
				}
			}
			filesOut, err := s.FindGalgameUpload(ctx, "owner", "story-project", req, fp)
			if operation == "DELETE" {
				if err != nil || len(filesOut) != 1 {
					t.Fatal("missing published receipt", err)
				}
			} else if !errors.As(err, &problem) || problem.Code != "upload_aborted" {
				t.Fatal("interrupted stage still pending", err)
			}
		})
	}
}
