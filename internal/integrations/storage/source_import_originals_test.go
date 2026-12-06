package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sourceOriginalsFixture(t *testing.T) (sourceReaderFixture, SourceAccountImporter, string) {
	t.Helper()
	return sourceApplyFixture(t, true, func(db *sql.DB) {
		var seq int
		var name, dbPath string
		if e := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &dbPath); e != nil {
			t.Fatal(e)
		}
		for _, owner := range []string{"owner-a", "owner-b"} {
			for _, v := range []string{"v1", "v2"} {
				body := []byte("---\nname: preserved\ndescription: exact original\n---\n# " + owner + " " + v + "\n")
				relative := "accounts/" + owner + "/integrations/skills/4skill-" + owner + "/" + v
				dir := filepath.Join(filepath.Dir(dbPath), relative)
				if e := os.MkdirAll(dir, 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(filepath.Join(dir, "SKILL.md"), body, 0600); e != nil {
					t.Fatal(e)
				}
				if _, e := db.Exec(`UPDATE integration_skill_versions SET storage_path=?,file_count=1,expanded_bytes=? WHERE skill_id=? AND version=?`, relative, len(body), "4skill-"+owner, v); e != nil {
					t.Fatal(e)
				}
			}
		}
	})
}
func TestSourceSkillOriginalsPreserveEveryVersionAndResumeWithoutReencrypting(t *testing.T) {
	f, m, root := sourceOriginalsFixture(t)
	ctx := context.Background()
	r, e := m.ImportWithSkillOriginals(ctx, f.request)
	if e != nil || r.State != "staged" || r.SkillVersions != 2 {
		t.Fatal(r, e)
	}
	versions, e := m.Store.SkillVersions(ctx, "4skill-owner-a")
	if e != nil || len(versions) != 2 {
		t.Fatal(e, versions)
	}
	for _, v := range []string{"v1", "v2"} {
		p := filepath.Join(root, "accounts/local-owner/integrations/skills/4skill-owner-a", v, "SKILL.md")
		b, e := os.ReadFile(p)
		if e != nil || !strings.Contains(string(b), "owner-a "+v) {
			t.Fatal(e)
		}
	}
	if _, e := os.Stat(filepath.Join(root, "accounts/local-owner/integrations/skills/4skill-owner-b")); !os.IsNotExist(e) {
		t.Fatal("other owner's skill leaked", e)
	}
	again, e := m.ImportWithSkillOriginals(ctx, f.request)
	if e != nil || again != r {
		t.Fatal("retry changed intent/receipt", again, e)
	}
	files, e := m.Store.SkillFiles(ctx, "4skill-owner-a", "v1")
	if e != nil || len(files.Files) != 1 {
		t.Fatal("files unavailable", e)
	}
	if _, e := os.Stat(filepath.Join(root, "accounts/local-owner/integrations/skills/4skill-owner-a/v1/SKILL.md")); e != nil {
		t.Fatal(e)
	}
}
func TestSourceSkillOriginalsRejectMissingChangedAndUnclaimedTargets(t *testing.T) {
	for _, mode := range []string{"missing", "changed", "symlink", "unclaimed", "extra-target"} {
		t.Run(mode, func(t *testing.T) {
			f, m, root := sourceOriginalsFixture(t)
			ctx := context.Background()
			source := filepath.Join(f.root, filepath.Dir(SourceIntegrationsPath), "accounts/owner-a/integrations/skills/4skill-owner-a/v1/SKILL.md")
			target := filepath.Join(root, "accounts/local-owner/integrations/skills/4skill-owner-a/v1")
			if mode == "extra-target" {
				if _, e := m.ImportWithSkillOriginals(ctx, f.request); e != nil {
					t.Fatal(e)
				}
				os.WriteFile(filepath.Join(target, "unclaimed.md"), []byte("unknown"), 0600)
			} else if mode == "unclaimed" {
				os.MkdirAll(target, 0700)
				os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("unknown"), 0600)
			} else {
				switch mode {
				case "missing":
					os.Remove(source)
				case "changed":
					os.WriteFile(source, []byte("changed"), 0600)
				case "symlink":
					os.Remove(source)
					os.Symlink("/etc/hosts", source)
				}
			}
			if _, e := m.ImportWithSkillOriginals(ctx, f.request); e == nil {
				t.Fatal("unconfirmed file closure accepted")
			}
			if mode != "extra-target" {
				sourceAssertEmpty(t, m.Store)
			}
		})
	}
}

func TestSourceIntegrationPublicationRequiresCompleteFilesAndAllowsLaterNativeEdits(t *testing.T) {
	f, m, root := sourceOriginalsFixture(t)
	ctx := context.Background()
	if ready, e := m.Store.VerifySourceImportPublication(ctx, f.targetCipher, SourcePublicationBinding{}); e != nil || ready {
		t.Fatal(ready, e)
	}
	if e := m.PublishSourceImport(ctx, f.request); e == nil {
		t.Fatal("uncommitted import published")
	}
	if _, e := m.ImportWithSkillOriginals(ctx, f.request); e != nil {
		t.Fatal(e)
	}
	if e := m.PublishSourceImport(ctx, f.request); e != nil {
		t.Fatal(e)
	}
	if e := m.PublishSourceImport(ctx, f.request); e != nil {
		t.Fatal("publication replay", e)
	}
	b := SourcePublicationBinding{SourceOwner: f.request.SourceOwner, TargetAccount: f.request.TargetAccount, ManifestSHA256: f.request.Business.Manifest.SHA256, IdentitySHA256: f.request.IdentitySHA256}
	ready, e := m.Store.VerifySourceImportPublication(ctx, f.targetCipher, b)
	if e != nil || !ready {
		t.Fatal(ready, e)
	}
	wrong := b
	wrong.TargetAccount = "another-account"
	if ready, e := m.Store.VerifySourceImportPublication(ctx, f.targetCipher, wrong); e == nil || ready {
		t.Fatal("publication crossed account")
	}
	if _, e := m.Store.db.Exec(`UPDATE integration_skills SET description='Native edit',revision=revision+1 WHERE owner_user_id='local-owner'`); e != nil {
		t.Fatal(e)
	}
	if ready, e := m.Store.VerifySourceImportPublication(ctx, f.targetCipher, b); e != nil || !ready {
		t.Fatal("legitimate edit invalidated component", e)
	}
	p := filepath.Join(root, SourceImportPublicationName)
	raw, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(p, []byte(strings.Replace(string(raw), "target-a", "wrong-account", 1)), 0600)
	if ready, e := m.Store.VerifySourceImportPublication(ctx, f.targetCipher, b); e == nil || ready {
		t.Fatal("tampered publication accepted")
	}
}
