package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"io"
	"path"
	"strings"
)

func (s *Store) SkillMarkdown(ctx context.Context, id, version string) (protocol.SkillText, error) {
	dir, _, err := s.skillVersionDirectory(ctx, id, version)
	if err != nil {
		return protocol.SkillText{}, err
	}
	names, err := dir.Names()
	dir.Close()
	if err != nil {
		return protocol.SkillText{}, err
	}
	name := ""
	for _, candidate := range names {
		if textutil.Fold(candidate) == "skill.md" {
			if name != "" {
				return protocol.SkillText{}, fault.New(422, "invalid_skill_file", "Skill 根目录存在多个 SKILL.md")
			}
			name = candidate
		}
	}
	if name == "" {
		return protocol.SkillText{}, fault.New(404, "not_found", "SKILL.md 不存在")
	}
	return s.SkillText(ctx, id, version, name)
}
func (s *Store) SkillImage(ctx context.Context, id, version, relative string) ([]byte, string, error) {
	media := skillImageTypes[strings.ToLower(path.Ext(relative))]
	if media == "" {
		return nil, "", fault.New(422, "invalid_skill_file", "这个文件不能按图片预览")
	}
	file, err := s.openSkillFile(ctx, id, version, relative, skillImageLimit)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, skillImageLimit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > skillImageLimit || !skillImageSignature(data, strings.ToLower(path.Ext(relative))) {
		return nil, "", fault.New(422, "invalid_skill_file", "Skill 图片格式或大小无效")
	}
	return data, media, nil
}
