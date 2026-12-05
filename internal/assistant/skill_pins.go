package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
	"golang.org/x/text/cases"
)

const maxSkillExpanded int64 = 100 << 20
const maxSkillArchive int64 = 110 << 20

type SkillMetadata struct{ Name, Version string }
type SkillArchive struct {
	File                 *os.File
	Version              string
	FileCount            int
	ExpandedBytes, Bytes int64
	SHA256               string
}

// SkillSource belongs to the current account's integration provider. Archive
// must return an owned temporary descriptor; LoadSkill always closes/removes it.
type SkillSource interface {
	Metadata(context.Context, string) (SkillMetadata, error)
	Archive(context.Context, string, string) (SkillArchive, error)
}

func skillUnavailable() error {
	return fault.New(409, "skill_unavailable", "会话Skill快照不可用")
}
func skillPath(value string) ([]string, error) {
	if !utf8.ValidString(value) || strings.ContainsAny(value, "\\\x00") {
		return nil, fault.New(422, "invalid_path", "Skill文件路径无效")
	}
	parts := strings.Split(value, "/")
	if len(parts) > 64 {
		return nil, fault.New(422, "invalid_path", "Skill路径层级过多")
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || len(p) > 255 {
			return nil, fault.New(422, "invalid_path", "Skill文件路径无效")
		}
	}
	return parts, nil
}
func skillChildPath(parent *privatefile.Directory, parts []string, create bool) (*privatefile.Directory, error) {
	var held *privatefile.Directory
	for _, part := range parts {
		next, err := parent.Child(part, create)
		if held != nil {
			held.Close()
		}
		if err != nil {
			return nil, err
		}
		held = next
		parent = next
	}
	return held, nil
}
func pinnedSnapshot(directory *privatefile.Directory, name string) (SkillSnapshot, error) {
	versions, err := directory.Names()
	if err != nil {
		return SkillSnapshot{}, err
	}
	if len(versions) != 1 || !pinnedSkillVersion.MatchString(versions[0]) {
		return SkillSnapshot{}, skillUnavailable()
	}
	version, err := directory.Child(versions[0], false)
	if err != nil {
		return SkillSnapshot{}, skillUnavailable()
	}
	defer version.Close()
	files, err := version.Names()
	if err != nil {
		return SkillSnapshot{}, err
	}
	sort.Strings(files)
	markdown := ""
	for _, file := range files {
		if strings.EqualFold(file, "skill.md") {
			if markdown != "" {
				return SkillSnapshot{}, skillUnavailable()
			}
			markdown = file
		}
	}
	if markdown == "" {
		return SkillSnapshot{}, skillUnavailable()
	}
	file, err := version.Open(markdown, 200000)
	if err != nil {
		return SkillSnapshot{}, skillUnavailable()
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 200001))
	if err != nil {
		return SkillSnapshot{}, err
	}
	value := SkillSnapshot{Name: name, Version: versions[0], Content: string(data), Path: markdown}
	return value, value.Validate()
}
func (r Records) LoadSkill(ctx context.Context, conversation, id string, source SkillSource) (SkillSnapshot, error) {
	if !skillIdentity.MatchString(id) || source == nil {
		return SkillSnapshot{}, fault.New(422, "invalid_path", "Skill标识或来源无效")
	}
	if err := r.authorizeMutation(ctx); err != nil {
		return SkillSnapshot{}, err
	}
	if _, err := r.get(ctx, r.store.db, conversation); err != nil {
		return SkillSnapshot{}, err
	}
	metadata, err := source.Metadata(ctx, id)
	if err != nil {
		return SkillSnapshot{}, err
	}
	if err = (SkillSnapshot{Name: metadata.Name, Version: metadata.Version, Path: "SKILL.md"}).Validate(); err != nil {
		return SkillSnapshot{}, err
	}
	unlock := r.store.lockWorkspace(conversation)
	defer unlock()
	if _, err = r.get(ctx, r.store.db, conversation); err != nil {
		return SkillSnapshot{}, err
	}
	relative, err := workspacePath(conversation)
	if err != nil {
		return SkillSnapshot{}, err
	}
	parent, err := privatefile.OpenDirectory(r.store.root, relative+"/skills", true)
	if err != nil {
		return SkillSnapshot{}, skillUnavailable()
	}
	defer parent.Close()
	cached, err := parent.Child(id, false)
	if err == nil {
		defer cached.Close()
		value, err := pinnedSnapshot(cached, metadata.Name)
		if err != nil {
			return value, err
		}
		current, err := source.Metadata(ctx, id)
		if err != nil {
			return SkillSnapshot{}, err
		}
		value.Name = current.Name
		if err = value.Validate(); err != nil {
			return SkillSnapshot{}, err
		}
		if err = r.authorizeMutation(ctx); err != nil {
			return SkillSnapshot{}, err
		}
		return value, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return SkillSnapshot{}, skillUnavailable()
	}
	archive, err := source.Archive(ctx, id, metadata.Version)
	if err != nil {
		return SkillSnapshot{}, err
	}
	if archive.File == nil {
		return SkillSnapshot{}, skillUnavailable()
	}
	defer archive.File.Close()
	defer os.Remove(archive.File.Name())
	if !pinnedSkillVersion.MatchString(archive.Version) || archive.Version != metadata.Version || archive.FileCount < 1 || archive.FileCount > 1000 || archive.ExpandedBytes < 1 || archive.ExpandedBytes > maxSkillExpanded || archive.Bytes < 1 || archive.Bytes > maxSkillArchive || len(archive.SHA256) != 64 {
		return SkillSnapshot{}, skillUnavailable()
	}
	info, err := archive.File.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != archive.Bytes {
		return SkillSnapshot{}, skillUnavailable()
	}
	if _, err = archive.File.Seek(0, io.SeekStart); err != nil {
		return SkillSnapshot{}, err
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(imageInputReader{ctx, archive.File}, archive.Bytes+1))
	if err != nil {
		return SkillSnapshot{}, err
	}
	if n != archive.Bytes || hex.EncodeToString(digest.Sum(nil)) != archive.SHA256 {
		return SkillSnapshot{}, skillUnavailable()
	}
	files, err := zipguard.Open(archive.File, archive.Bytes, zipguard.Limits{Entries: 1000, ArchiveBytes: maxSkillArchive, ExpandedBytes: maxSkillExpanded})
	if err != nil {
		return SkillSnapshot{}, err
	}
	if len(files) != archive.FileCount {
		return SkillSnapshot{}, skillUnavailable()
	}
	seen := map[string]bool{}
	var total int64
	for name, file := range files {
		if _, err = skillPath(name); err != nil {
			return SkillSnapshot{}, err
		}
		folded := cases.Fold().String(name)
		if seen[folded] || file.Mode().IsDir() {
			return SkillSnapshot{}, skillUnavailable()
		}
		seen[folded] = true
		total += int64(file.UncompressedSize64)
	}
	if total != archive.ExpandedBytes {
		return SkillSnapshot{}, skillUnavailable()
	}
	stageName := ".amadeus-pin-" + rand.Text()
	stage, err := parent.Child(stageName, true)
	if err != nil {
		return SkillSnapshot{}, err
	}
	defer stage.Close()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		parent.RemoveDirectory(cleanup, stageName)
	}()
	version, err := stage.Child(archive.Version, true)
	if err != nil {
		return SkillSnapshot{}, err
	}
	defer version.Close()
	for name, file := range files {
		parts, _ := skillPath(name)
		destination := version
		if len(parts) > 1 {
			destination, err = skillChildPath(version, parts[:len(parts)-1], true)
			if err != nil {
				return SkillSnapshot{}, err
			}
		}
		reader, openErr := file.Open()
		if openErr != nil {
			if destination != version {
				destination.Close()
			}
			return SkillSnapshot{}, skillUnavailable()
		}
		copied, copyErr := destination.Replace(ctx, parts[len(parts)-1], reader, int64(file.UncompressedSize64), func(prior *os.File) error {
			if prior != nil {
				return skillUnavailable()
			}
			return nil
		})
		reader.Close()
		if destination != version {
			destination.Close()
		}
		if copyErr != nil {
			return SkillSnapshot{}, copyErr
		}
		if copied != int64(file.UncompressedSize64) {
			return SkillSnapshot{}, skillUnavailable()
		}
	}
	// Reopen to obtain a fresh directory enumeration after staged preparation.
	prepared, err := parent.Child(stageName, false)
	if err != nil {
		return SkillSnapshot{}, err
	}
	value, err := pinnedSnapshot(prepared, metadata.Name)
	prepared.Close()
	if err != nil {
		return value, err
	}
	err = parent.PublishDirectory(ctx, stageName, id, func() error {
		current, err := source.Metadata(ctx, id)
		if err != nil {
			return err
		}
		if current.Name == "" {
			return skillUnavailable()
		}
		value.Name = current.Name
		if err = value.Validate(); err != nil {
			return err
		}
		if _, err = r.get(ctx, r.store.db, conversation); err != nil {
			return err
		}
		return r.authorizeMutation(ctx)
	})
	if err != nil {
		return SkillSnapshot{}, err
	}
	return value, nil
}

func (r Records) ReadSkillFile(ctx context.Context, conversation, id, version, path string) (json.RawMessage, error) {
	if !skillIdentity.MatchString(id) || !pinnedSkillVersion.MatchString(version) {
		return nil, fault.New(422, "invalid_path", "Skill标识或版本无效")
	}
	parts, err := skillPath(path)
	if err != nil {
		return nil, err
	}
	unlock := r.store.lockWorkspace(conversation)
	defer unlock()
	if _, err = r.get(ctx, r.store.db, conversation); err != nil {
		return nil, err
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	relative, err := workspacePath(conversation)
	if err != nil {
		return nil, err
	}
	parent, err := privatefile.OpenDirectory(r.store.root, relative+"/skills/"+id, false)
	if err != nil {
		return nil, fault.New(404, "not_found", "会话Skill不存在")
	}
	defer parent.Close()
	versions, err := parent.Names()
	if err != nil {
		return nil, err
	}
	if len(versions) != 1 || versions[0] != version {
		return nil, skillUnavailable()
	}
	dir, err := parent.Child(version, false)
	if err != nil {
		return nil, skillUnavailable()
	}
	defer dir.Close()
	if len(parts) > 1 {
		dir, err = skillChildPath(dir, parts[:len(parts)-1], false)
		if err != nil {
			return nil, fault.New(404, "not_found", "Skill文件不存在")
		}
		defer dir.Close()
	}
	file, err := dir.Open(parts[len(parts)-1], 1<<20)
	if errors.Is(err, privatefile.ErrFileTooLarge) {
		return nil, fault.New(422, "file_too_large", "Skill文件超过1MiB")
	}
	if err != nil {
		return nil, fault.New(404, "not_found", "Skill文件不存在")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(imageInputReader{ctx, file}, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fault.New(422, "file_too_large", "Skill文件超过1MiB")
	}
	if !utf8.Valid(data) {
		return nil, fault.New(422, "unsupported_file", "Skill文件不是UTF-8文本")
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"path": path, "bytes": len(data), "content": string(data)})
}
