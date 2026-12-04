package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSkillArchiveExportsActualOwnedFilesAndSkipsExternalLinks(t *testing.T) {
	s, root, pixel := seedSkillFiles(t)
	outside := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(outside, []byte("private-not-exported"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	file, err := s.SkillArchive(context.Background(), "skill", "v1")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	defer os.Remove(file.Name())
	info, _ := file.Stat()
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range archive.File {
		names = append(names, entry.Name)
		body, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(body)
		body.Close()
		if err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(entry.Name)))
		if err != nil || !bytes.Equal(original, data) {
			t.Fatal("changed original", entry.Name, err)
		}
		if entry.Name == "pixel.png" && !bytes.Equal(data, pixel) {
			t.Fatal("image bytes changed")
		}
	}
	if !slices.Equal(names, []string{"SKILL.md", "notes/中文.txt", "pixel.png"}) {
		t.Fatal(names)
	}
	if _, err = s.SkillArchive(context.Background(), "foreign", "v1"); err == nil {
		t.Fatal("foreign archive")
	}
	if _, err = s.SkillArchive(context.Background(), "skill", "v2"); err == nil {
		t.Fatal("missing version archive")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.SkillArchive(ctx, "skill", "v1"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	large, err := os.Create(filepath.Join(root, "too-large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	err = large.Truncate(skillExpandedLimit + 1)
	large.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SkillArchive(context.Background(), "skill", "v1"); err == nil {
		t.Fatal("expanded capacity ignored")
	}
}
