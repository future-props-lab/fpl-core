package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seedSkillFiles(t *testing.T) (*Store, string, []byte) {
	t.Helper()
	s, _, _ := configurationFixture(t)
	stamp := "2026-01-01 00:00:00"
	_, err := s.db.Exec(`INSERT INTO integration_skills(id,owner_user_id,name,description,default_version,latest_version,tags,enabled,status,status_message,revision,created_at,updated_at) VALUES('skill','local-owner','Owned Skill','Description','v1','v1','[]',1,'healthy','',0,?,?)`, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO integration_skill_versions(id,skill_id,version,name,description,storage_path,content_sha256,file_count,expanded_bytes,created_at) VALUES('version','skill','v1','Owned Skill','Description','/forbidden/old/absolute/path',?,3,100,?)`, strings.Repeat("a", 64), stamp)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(s.root, "accounts/local-owner/integrations/skills/skill/v1")
	if err = os.MkdirAll(filepath.Join(root, "notes"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"SKILL.md": "---\nname: Owned Skill\ndescription: Synthetic description\n---\n# Actual skill content\n", "notes/中文.txt": "实际版本中的文本"} {
		if err = os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var imageData bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 1, 1))
	picture.Set(0, 0, color.RGBA{12, 34, 56, 255})
	if err = png.Encode(&imageData, picture); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "pixel.png"), imageData.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return s, root, imageData.Bytes()
}
func TestSkillVersionsAndContentFollowOwnedMovedLayoutNotStoredAbsolutePath(t *testing.T) {
	s, _, pixel := seedSkillFiles(t)
	ctx := context.Background()
	versions, err := s.SkillVersions(ctx, "skill")
	if err != nil || len(versions) != 1 {
		t.Fatal(versions, err)
	}
	raw, _ := json.Marshal(versions)
	if bytes.Contains(raw, []byte("forbidden")) || bytes.Contains(raw, []byte("storage_path")) {
		t.Fatal("private path exposed")
	}
	files, err := s.SkillFiles(ctx, "skill", "v1")
	if err != nil || len(files.Files) != 3 {
		t.Fatal(files, err)
	}
	if files.Files[1].Path != "notes/中文.txt" || files.Files[2].Kind != "image" {
		t.Fatal(files)
	}
	text, err := s.SkillText(ctx, "skill", "v1", "notes/中文.txt")
	if err != nil || text.Content != "实际版本中的文本" {
		t.Fatal(text, err)
	}
	markdown, err := s.SkillMarkdown(ctx, "skill", "v1")
	if err != nil || !strings.Contains(markdown.Content, "# Actual skill content") {
		t.Fatal(markdown, err)
	}
	data, media, err := s.SkillImage(ctx, "skill", "v1", "pixel.png")
	if err != nil || media != "image/png" || !bytes.Equal(data, pixel) {
		t.Fatal(media, err)
	}
	if _, err = s.SkillFiles(ctx, "foreign", "v1"); err == nil {
		t.Fatal("foreign Skill read")
	}
	oldRoot := s.root
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	moved := oldRoot + "-moved"
	if err = os.Rename(oldRoot, moved); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(moved)
	reopened, err := Open(ctx, moved)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if text, err = reopened.SkillText(ctx, "skill", "v1", "notes/中文.txt"); err != nil || text.Content != "实际版本中的文本" {
		t.Fatal("movable layout lost", text, err)
	}
}
func TestSkillReadsRejectTraversalLinksMissingVersionsAndUnsafePreviews(t *testing.T) {
	s, root, _ := seedSkillFiles(t)
	ctx := context.Background()
	outside := filepath.Join(integrationRoot(t), "private.txt")
	if err := os.WriteFile(outside, []byte("not-readable"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"../../secret.key", "/private.txt", "notes/../SKILL.md", "notes//中文.txt", "notes\\中文.txt", "link.txt"} {
		if _, err := s.SkillText(ctx, "skill", "v1", relative); err == nil {
			t.Fatal("unsafe path accepted", relative)
		}
	}
	files, err := s.SkillFiles(ctx, "skill", "v1")
	if err != nil || len(files.Files) != 3 {
		t.Fatal("link listed", files, err)
	}
	longName := strings.Repeat("长", 70) + ".txt"
	if err = os.WriteFile(filepath.Join(root, longName), []byte("long original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SkillText(ctx, "skill", "v1", longName); err != nil {
		t.Fatal("legacy long basename rejected", err)
	}
	for name, body := range map[string][]byte{"binary.txt": {0, 1, 2}, "invalid.txt": {255, 254}, "fake.png": []byte("not an image"), "large.txt": bytes.Repeat([]byte("x"), int(skillTextLimit)+1)} {
		if err = os.WriteFile(filepath.Join(root, name), body, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = s.SkillText(ctx, "skill", "v1", name); err == nil {
			t.Fatal("unsafe text preview", name)
		}
	}
	if _, _, err = s.SkillImage(ctx, "skill", "v1", "fake.png"); err == nil {
		t.Fatal("fake image accepted")
	}
	if err = os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SkillFiles(ctx, "skill", "v1"); err == nil {
		t.Fatal("missing content became empty list")
	}
}
