package storage

import (
	"bytes"
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

func (s *Store) SkillFiles(ctx context.Context, id, version string) (protocol.SkillFiles, error) {
	out := protocol.SkillFiles{Version: version, Files: []protocol.SkillFile{}}
	directory, root, err := s.skillVersionDirectory(ctx, id, version)
	if err != nil {
		return out, err
	}
	defer directory.Close()
	var walk func(*privatefile.Directory, string, int) error
	walk = func(dir *privatefile.Directory, relative string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > 64 {
			return fault.New(413, "skill_capacity", "Skill 目录层级超过限制")
		}
		names, err := dir.Names()
		if err != nil {
			return err
		}
		slices.Sort(names)
		for _, name := range names {
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || !utf8.ValidString(name) {
				return fault.New(422, "invalid_skill_path", "Skill 文件路径无效")
			}
			p := name
			if relative != "" {
				p = relative + "/" + name
			}
			file, err := dir.Open(name, math.MaxInt64)
			if errors.Is(err, privatefile.ErrNotRegular) {
				child, err := privatefile.OpenDirectory(s.root, root+"/"+p, false)
				if err != nil {
					continue
				}
				err = walk(child, p, depth+1)
				child.Close()
				if err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			info, err := file.Stat()
			if err != nil {
				file.Close()
				return err
			}
			kind, err := skillFileKind(file, name, info.Size())
			file.Close()
			if err != nil {
				return err
			}
			out.Files = append(out.Files, protocol.SkillFile{Path: p, Size: info.Size(), Kind: kind})
			if len(out.Files) > 1000 {
				return fault.New(413, "skill_capacity", "Skill 文件数量超过限制")
			}
		}
		return nil
	}
	if err = walk(directory, "", 0); err != nil {
		return out, err
	}
	slices.SortFunc(out.Files, func(a, b protocol.SkillFile) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}
func skillRelative(value string) (string, error) {
	if value == "" || textutil.Trim(value) != value || utf8.RuneCountInString(value) > 1024 || strings.ContainsAny(value, "\\\x00") || path.IsAbs(value) || path.Clean(value) != value || value == "." || value == ".." || strings.HasPrefix(value, "../") {
		return "", fault.New(422, "invalid_skill_path", "Skill 文件路径无效")
	}
	return value, nil
}
func (s *Store) openSkillFile(ctx context.Context, id, version, relative string, limit int64) (*os.File, error) {
	relative, err := skillRelative(relative)
	if err != nil {
		return nil, err
	}
	directory, root, err := s.skillVersionDirectory(ctx, id, version)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	parent := path.Dir(relative)
	if parent != "." {
		directory, err = privatefile.OpenDirectory(s.root, root+"/"+parent, false)
		if err != nil {
			return nil, fault.New(404, "not_found", "Skill 文件不存在")
		}
		defer directory.Close()
	}
	file, err := directory.Open(path.Base(relative), limit)
	if errors.Is(err, privatefile.ErrFileTooLarge) {
		return nil, fault.New(422, "skill_file_too_large", "Skill 文件超过预览大小限制")
	}
	if err != nil {
		return nil, fault.New(404, "not_found", "Skill 文件不存在")
	}
	return file, nil
}
func (s *Store) SkillText(ctx context.Context, id, version, relative string) (protocol.SkillText, error) {
	out := protocol.SkillText{Version: version, Path: relative}
	file, err := s.openSkillFile(ctx, id, version, relative, skillTextLimit)
	if err != nil {
		return out, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return out, err
	}
	kind, err := skillFileKind(file, relative, info.Size())
	if err != nil {
		return out, err
	}
	if kind != "text" {
		return out, fault.New(422, "invalid_skill_file", "这个文件不能按文本预览")
	}
	data, err := io.ReadAll(io.LimitReader(file, skillTextLimit+1))
	if err != nil {
		return out, err
	}
	if int64(len(data)) > skillTextLimit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return out, fault.New(422, "invalid_skill_file", "Skill 文本内容无效")
	}
	out.Content = string(data)
	return out, nil
}
