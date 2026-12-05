package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"reflect"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/archiveio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const skillExpandedLimit = 100 << 20

// SkillArchive snapshots actual owned files, never the historical absolute path.
// Verify again before returning so a concurrent version/file change cannot become
// a successful download. The uploaded ZIP's digest is not a rebuilt ZIP digest.
func (s *Store) SkillArchive(ctx context.Context, id, version string) (_ *os.File, err error) {
	before, err := s.SkillVersion(ctx, id, version)
	if err != nil {
		return nil, err
	}
	members, err := s.skillArchiveMembers(ctx, id, version)
	if err != nil {
		return nil, err
	}
	file, err := archiveio.Build(ctx, members, archiveio.Limits{Members: 1000, Bytes: skillExpandedLimit, NameBytes: 4 << 20}, func(ctx context.Context, member archiveio.Member, out io.Writer) error {
		source, err := s.openSkillFile(ctx, id, version, member.Path, skillExpandedLimit)
		if err != nil {
			return err
		}
		defer source.Close()
		_, err = io.Copy(out, io.LimitReader(source, skillExpandedLimit+1))
		return err
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	current, err := s.skillArchiveMembers(ctx, id, version)
	if err != nil {
		return nil, err
	}
	after, err := s.SkillVersion(ctx, id, version)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(members, current) || !reflect.DeepEqual(before, after) {
		return nil, fault.New(409, "revision_conflict", "Skill 版本在归档期间已改变")
	}
	return file, nil
}

func (s *Store) skillArchiveMembers(ctx context.Context, id, version string) ([]archiveio.Member, error) {
	files, err := s.SkillFiles(ctx, id, version)
	if err != nil {
		return nil, err
	}
	members := make([]archiveio.Member, 0, len(files.Files))
	var total int64
	for _, item := range files.Files {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if item.Size < 0 || item.Size > skillExpandedLimit-total {
			return nil, fault.New(413, "skill_capacity", "Skill 归档内容超过大小限制")
		}
		source, err := s.openSkillFile(ctx, id, version, item.Path, skillExpandedLimit)
		if err != nil {
			return nil, err
		}
		digest := sha256.New()
		n, err := io.Copy(digest, io.LimitReader(source, item.Size+1))
		source.Close()
		if err != nil {
			return nil, err
		}
		if n != item.Size {
			return nil, fault.New(409, "revision_conflict", "Skill 文件在读取期间已改变")
		}
		total += n
		members = append(members, archiveio.Member{Path: item.Path, Bytes: n, SHA256: hex.EncodeToString(digest.Sum(nil))})
	}
	return members, nil
}
