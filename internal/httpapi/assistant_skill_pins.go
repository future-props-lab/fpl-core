package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type conversationSkills struct {
	records      assistant.Records
	conversation string
	source       integrationSkills
}

func (p conversationSkills) Load(ctx context.Context, id string) (assistant.SkillSnapshot, error) {
	return p.records.LoadSkill(ctx, p.conversation, id, p.source)
}
func (p conversationSkills) Read(ctx context.Context, id, version, path string) (json.RawMessage, error) {
	return p.records.ReadSkillFile(ctx, p.conversation, id, version, path)
}

type integrationSkills struct {
	store     *integrationstorage.Store
	authorize func(context.Context) error
}

func (p integrationSkills) Metadata(ctx context.Context, id string) (assistant.SkillMetadata, error) {
	if err := p.authorize(ctx); err != nil {
		return assistant.SkillMetadata{}, err
	}
	if p.store == nil {
		return assistant.SkillMetadata{}, fault.New(503, "skill_snapshot_unavailable", "账号Skill存储未连接")
	}
	row, err := p.store.Record(ctx, "skills", id)
	if err != nil {
		return assistant.SkillMetadata{}, err
	}
	enabled, _ := row["enabled"].(bool)
	name, _ := row["name"].(string)
	version, _ := row["default_version"].(string)
	if !enabled || name == "" || version == "" {
		return assistant.SkillMetadata{}, fault.New(409, "skill_unavailable", "Skill尚未启用或默认版本无效")
	}
	if err = p.authorize(ctx); err != nil {
		return assistant.SkillMetadata{}, err
	}
	return assistant.SkillMetadata{Name: name, Version: version}, nil
}
func (p integrationSkills) Archive(ctx context.Context, id, version string) (_ assistant.SkillArchive, err error) {
	metadata, err := p.Metadata(ctx, id)
	if err != nil {
		return assistant.SkillArchive{}, err
	}
	if metadata.Version != version {
		return assistant.SkillArchive{}, fault.New(409, "revision_conflict", "Skill默认版本已改变")
	}
	row, err := p.store.SkillVersion(ctx, id, version)
	if err != nil {
		return assistant.SkillArchive{}, err
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return assistant.SkillArchive{}, err
	}
	var counts struct {
		FileCount     int   `json:"file_count"`
		ExpandedBytes int64 `json:"expanded_bytes"`
	}
	if err = json.Unmarshal(raw, &counts); err != nil {
		return assistant.SkillArchive{}, err
	}
	file, err := p.store.SkillArchive(ctx, id, version)
	if err != nil {
		return assistant.SkillArchive{}, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return assistant.SkillArchive{}, err
	}
	digest := sha256.New()
	if _, err = io.Copy(digest, io.LimitReader(file, (110<<20)+1)); err != nil {
		return assistant.SkillArchive{}, err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return assistant.SkillArchive{}, err
	}
	if _, err = p.Metadata(ctx, id); err != nil {
		return assistant.SkillArchive{}, err
	}
	return assistant.SkillArchive{File: file, Version: version, FileCount: counts.FileCount, ExpandedBytes: counts.ExpandedBytes, Bytes: info.Size(), SHA256: hex.EncodeToString(digest.Sum(nil))}, nil
}
