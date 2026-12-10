package storage

import (
	"context"
	"errors"
	"io"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/skillarchive"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

type preparedSkill struct {
	release                               func()
	mu                                    sync.Mutex
	store                                 *Store
	input                                 protocol.SkillUploadMetadata
	plan                                  skillarchive.Plan
	id, version, versionID, stage, target string
	published, retain, closed, attempted  bool
}

func (s *Store) PrepareSkill(ctx context.Context, q protocol.SkillUploadMetadata, plan skillarchive.Plan) (_ integrations.PreparedSkill, err error) {
	q.Tags = slices.Clone(q.Tags)
	if q.Tags == nil {
		q.Tags = []string{}
	}
	if q.ExpectedRevision != nil {
		expected := *q.ExpectedRevision
		q.ExpectedRevision = &expected
	}
	plan.Files = slices.Clone(plan.Files)
	p := &preparedSkill{store: s, input: q, plan: plan, id: q.ID, version: "v1", versionID: uuid.NewString()}
	if q.ID != "" && (!validSkillSegment(q.ID) || q.ExpectedRevision == nil) {
		return nil, fault.New(422, "invalid_skill_archive", "Skill 标识或修订无效")
	}
	if p.id == "" {
		p.id = uuid.NewString()
	}
	p.release, err = s.skillOperations.Acquire(ctx, p.id)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, p.Close())
		}
	}()
	if q.ID == "" {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM integration_skills WHERE owner_user_id=? AND name=?`, "local-owner", plan.Name).Scan(&exists); err != nil {
			return nil, err
		}
		if exists != 0 {
			return nil, fault.New(409, "duplicate_integration", "集成名称已存在")
		}
	} else {
		current, e := s.Record(ctx, "skills", q.ID)
		if e != nil {
			return nil, e
		}
		if e = checkIntegrationRevision(current, *q.ExpectedRevision, true); e != nil {
			return nil, e
		}
		if current["name"] != plan.Name {
			return nil, fault.New(422, "invalid_skill_archive", "新版本 name 必须与 Skill 一致")
		}
		latest, ok := current["latest_version"].(string)
		if !ok || !skillVersionPattern.MatchString(latest) {
			return nil, fault.New(503, "integration_corrupt", "Skill 最新版本不可读")
		}
		n, ok := new(big.Int).SetString(strings.TrimPrefix(latest, "v"), 10)
		if !ok {
			return nil, fault.New(503, "integration_corrupt", "Skill 最新版本不可读")
		}
		p.version = "v" + n.Add(n, big.NewInt(1)).String()
		if len(p.version) > 24 {
			return nil, fault.New(409, "skill_capacity", "Skill 版本编号超过接口限制")
		}
	}
	parent := "accounts/local-owner/integrations/skills/" + p.id
	dir, err := privatefile.OpenDirectory(s.root, parent, true)
	if err != nil {
		return nil, err
	}
	dir.Close()
	p.stage = parent + "/.go-stage-" + uuid.NewString()
	p.target = parent + "/" + p.version
	dir, err = privatefile.OpenDirectory(s.root, p.stage, true)
	if err != nil {
		return nil, err
	}
	dir.Close()
	for _, file := range plan.Files {
		relative := p.stage
		if parent := path.Dir(file.Path); parent != "." {
			relative += "/" + parent
		}
		directory, e := privatefile.OpenDirectory(s.root, relative, true)
		if e != nil {
			return nil, e
		}
		e = prepareSkillMember(ctx, directory, file)
		directory.Close()
		if e != nil {
			return nil, e
		}
	}
	return p, nil
}

func prepareSkillMember(ctx context.Context, dir *privatefile.Directory, member skillarchive.File) error {
	input, output := io.Pipe()
	done := make(chan error, 1)
	go func() { err := member.Copy(ctx, output); output.CloseWithError(err); done <- err }()
	_, err := dir.Replace(ctx, path.Base(member.Path), input, member.Bytes, func(current *os.File) error {
		if current != nil {
			return fault.New(409, "skill_archive_changed", "暂存文件已存在，未覆盖")
		}
		return nil
	})
	input.CloseWithError(err)
	copyErr := <-done
	if err != nil {
		return err
	}
	return copyErr
}

func (p *preparedSkill) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	if p.release != nil {
		defer p.release()
	}
	if p.published {
		if p.retain {
			return nil
		}
		return privatefile.RemoveDirectory(p.store.root, p.target)
	}
	if p.stage != "" {
		return privatefile.RemoveDirectory(p.store.root, p.stage)
	}
	return nil
}

func (p *preparedSkill) publish() error {
	// Both paths have the same rooted, checked parent. Publication never adopts
	// an old directory, including an empty one or another unknown transfer.
	err := privatefile.PublishDirectory(filepath.Join(p.store.root, filepath.FromSlash(p.stage)), filepath.Join(p.store.root, filepath.FromSlash(p.target)))
	if err != nil {
		return err
	}
	p.published = true
	return nil
}

func (p *preparedSkill) absoluteTarget() string {
	return filepath.Join(p.store.root, filepath.FromSlash(p.target))
}
