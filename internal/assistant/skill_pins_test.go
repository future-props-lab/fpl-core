package assistant

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type pinSource struct {
	name, version string
	files         map[string][]byte
	archives      atomic.Int32
	denied        atomic.Bool
	beforeReturn  func(*SkillArchive)
}

func (s *pinSource) Metadata(context.Context, string) (SkillMetadata, error) {
	if s.denied.Load() {
		return SkillMetadata{}, fmt.Errorf("disabled")
	}
	return SkillMetadata{s.name, s.version}, nil
}
func (s *pinSource) Archive(_ context.Context, _ string, version string) (SkillArchive, error) {
	s.archives.Add(1)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	var total int64
	for name, data := range s.files {
		w, err := z.Create(name)
		if err != nil {
			return SkillArchive{}, err
		}
		if _, err = w.Write(data); err != nil {
			return SkillArchive{}, err
		}
		total += int64(len(data))
	}
	if err := z.Close(); err != nil {
		return SkillArchive{}, err
	}
	f, err := os.CreateTemp("", "synthetic-skill-*.zip")
	if err != nil {
		return SkillArchive{}, err
	}
	if _, err = f.Write(b.Bytes()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return SkillArchive{}, err
	}
	f.Seek(0, 0)
	sum := sha256.Sum256(b.Bytes())
	out := SkillArchive{File: f, Version: version, FileCount: len(s.files), ExpandedBytes: total, Bytes: int64(b.Len()), SHA256: hex.EncodeToString(sum[:])}
	if s.beforeReturn != nil {
		s.beforeReturn(&out)
	}
	return out, nil
}
func defaultPinSource() *pinSource {
	return &pinSource{name: "中文技能", version: "v1", files: map[string][]byte{"SKILL.md": []byte("# 固定指令"), "notes/中文.txt": []byte("固定版本文件"), "raw.bin": {0xff, 0xfe}, "large.txt": bytes.Repeat([]byte("x"), (1<<20)+1)}}
}
func TestConversationSkillPinIsImmutableAcrossDefaultChangesConcurrentLoadsAndRestart(t *testing.T) {
	store, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	source := defaultPinSource()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			pin, err := r.LoadSkill(ctx, c.ID, "chosen", source)
			if err != nil || pin.Version != "v1" || pin.Content != "# 固定指令" {
				t.Error(pin, err)
			}
		})
	}
	wg.Wait()
	if source.archives.Load() != 1 {
		t.Fatal("concurrent duplicate archives", source.archives.Load())
	}
	source.version = "v2"
	source.name = "当前名称"
	source.files["SKILL.md"] = []byte("new default must not replace old pin")
	pin, err := r.LoadSkill(ctx, c.ID, "chosen", source)
	if err != nil || pin.Version != "v1" || pin.Name != "当前名称" || pin.Content != "# 固定指令" {
		t.Fatal(pin, err)
	}
	raw, err := r.ReadSkillFile(ctx, c.ID, "chosen", "v1", "notes/中文.txt")
	if err != nil || !strings.Contains(string(raw), "固定版本文件") {
		t.Fatal(string(raw), err)
	}
	for _, p := range []string{"../escape", "/absolute", "notes//中文.txt", "notes\\中文.txt", "notes/./中文.txt"} {
		if _, err = r.ReadSkillFile(ctx, c.ID, "chosen", "v1", p); err == nil {
			t.Fatal("unsafe pin path", p)
		}
	}
	for _, p := range []string{"raw.bin", "large.txt"} {
		if _, err = r.ReadSkillFile(ctx, c.ID, "chosen", "v1", p); err == nil {
			t.Fatal("invalid text returned", p)
		}
	}
	if _, err = r.ReadSkillFile(ctx, c.ID, "chosen", "v2", "SKILL.md"); err == nil {
		t.Fatal("read unpinned version")
	}
	source.denied.Store(true)
	if _, err = r.LoadSkill(ctx, c.ID, "chosen", source); err == nil {
		t.Fatal("disabled Skill returned cached instructions")
	}
	source.denied.Store(false)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	again, _ := reopened.Records("account-a", "account-a")
	pin, err = again.LoadSkill(ctx, c.ID, "chosen", source)
	if err != nil || pin.Version != "v1" || source.archives.Load() != 1 {
		t.Fatal("pin did not survive reopen", pin, err)
	}
	foreign, _ := reopened.Records("account-b", "account-b")
	if _, err = foreign.ReadSkillFile(ctx, c.ID, "chosen", "v1", "SKILL.md"); err == nil {
		t.Fatal("pin crossed account")
	}
}
func TestSkillPinRejectsBadInventoryAndCleansOnlyUnpublishedStage(t *testing.T) {
	for _, kind := range []string{"sha", "crc", "length", "count", "expanded", "traversal", "duplicate-fold", "directory", "instructions-limit", "late-disable", "late-authority"} {
		t.Run(kind, func(t *testing.T) {
			_, r, root := fixture(t)
			ctx := context.Background()
			c, _ := r.Create(ctx)
			source := defaultPinSource()
			allowed := true
			r = r.WithAuthorization(func(context.Context) error {
				if !allowed {
					return fmt.Errorf("revoked")
				}
				return nil
			})
			switch kind {
			case "sha":
				source.beforeReturn = func(a *SkillArchive) { a.SHA256 = strings.Repeat("0", 64) }
			case "crc":
				source.beforeReturn = func(a *SkillArchive) {
					archive, err := zip.NewReader(a.File, a.Bytes)
					if err != nil {
						t.Fatal(err)
					}
					offset, err := archive.File[0].DataOffset()
					if err != nil {
						t.Fatal(err)
					}
					data := []byte{0}
					if _, err = a.File.ReadAt(data, offset); err != nil {
						t.Fatal(err)
					}
					data[0] ^= 0xff
					if _, err = a.File.WriteAt(data, offset); err != nil {
						t.Fatal(err)
					}
					a.File.Seek(0, 0)
					hash := sha256.New()
					if _, err = io.Copy(hash, a.File); err != nil {
						t.Fatal(err)
					}
					a.SHA256 = hex.EncodeToString(hash.Sum(nil))
					a.File.Seek(0, 0)
				}
			case "length":
				source.beforeReturn = func(a *SkillArchive) { a.Bytes++ }
			case "count":
				source.beforeReturn = func(a *SkillArchive) { a.FileCount++ }
			case "expanded":
				source.beforeReturn = func(a *SkillArchive) { a.ExpandedBytes++ }
			case "traversal":
				source.files["../escape"] = []byte("bad")
			case "duplicate-fold":
				source.files["skill.MD"] = []byte("ambiguous")
			case "directory":
				source.files["empty/"] = nil
			case "instructions-limit":
				source.files["SKILL.md"] = []byte(strings.Repeat("字", 50001))
			case "late-disable":
				source.beforeReturn = func(*SkillArchive) { source.denied.Store(true) }
			case "late-authority":
				source.beforeReturn = func(*SkillArchive) { allowed = false }
			}
			if _, err := r.LoadSkill(ctx, c.ID, "chosen", source); err == nil {
				t.Fatal("invalid pin accepted")
			}
			parent := filepath.Join(root, "workspaces", c.ID, "skills")
			entries, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatal("published invalid pin or leaked stage", entries)
			}
		})
	}
}
func TestSkillPinRejectsUnknownOrLinkedCacheAndLinkedFiles(t *testing.T) {
	_, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	source := defaultPinSource()
	if _, err := r.LoadSkill(ctx, c.ID, "chosen", source); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "workspaces", c.ID, "skills", "chosen", "v1")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	os.WriteFile(outside, []byte("private external"), 0600)
	os.Symlink(outside, filepath.Join(path, "linked.txt"))
	if _, err := r.ReadSkillFile(ctx, c.ID, "chosen", "v1", "linked.txt"); err == nil {
		t.Fatal("linked pin file read")
	}
	os.Mkdir(filepath.Join(filepath.Dir(path), "v2"), 0700)
	if _, err := r.LoadSkill(ctx, c.ID, "chosen", source); err == nil {
		t.Fatal("ambiguous versions adopted")
	}
	if _, err := r.ReadSkillFile(ctx, c.ID, "chosen", "v1", "SKILL.md"); err == nil {
		t.Fatal("ambiguous pin read")
	}
	source.archives.Store(0)
	os.Symlink(filepath.Dir(outside), filepath.Join(filepath.Dir(filepath.Dir(path)), "linked"))
	if _, err := r.LoadSkill(ctx, c.ID, "linked", source); err == nil || source.archives.Load() != 0 {
		t.Fatal("linked cache adopted")
	}
	data, _ := os.ReadFile(outside)
	if string(data) != "private external" {
		t.Fatal("external file changed")
	}
	// Ensure the read DTO remains the original path/bytes/content contract.
	os.Remove(filepath.Join(filepath.Dir(path), "v2"))
	raw, err := r.ReadSkillFile(ctx, c.ID, "chosen", "v1", "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	json.Unmarshal(raw, &value)
	if value["path"] != "SKILL.md" || value["content"] != "# 固定指令" {
		t.Fatal(value)
	}
}
