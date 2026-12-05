package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Commit is a single attempt. Unknown SQLite commit results retain published
// originals and are never retried or reported as a successful version.
func (p *preparedSkill) Commit(ctx context.Context) (map[string]any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.attempted {
		return nil, fault.New(409, "skill_preparation_closed", "Skill 暂存已关闭或使用")
	}
	p.attempted = true
	s := p.store
	var out map[string]any
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		stamp := s.now().UTC().Format("2006-01-02 15:04:05.000000")
		if p.input.ID == "" {
			tags, err := json.Marshal(p.input.Tags)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO integration_skills(id,owner_user_id,name,description,default_version,latest_version,tags,enabled,status,status_message,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,0,?,?)`, p.id, "local-owner", p.plan.Name, p.plan.Description, "v1", "v1", string(tags), p.input.Enabled, "healthy", "", stamp, stamp)
			if err != nil {
				return publicWriteError(err)
			}
		} else {
			current, err := readRecord(ctx, tx, "skills", p.id)
			if err != nil {
				return err
			}
			if err = checkIntegrationRevision(current, *p.input.ExpectedRevision, true); err != nil {
				return err
			}
			if current["name"] != p.plan.Name {
				return fault.New(422, "invalid_skill_archive", "新版本 name 必须与 Skill 一致")
			}
			_, err = tx.ExecContext(ctx, `UPDATE integration_skills SET description=?,latest_version=?,revision=revision+1,updated_at=? WHERE owner_user_id=? AND id=? AND revision=?`, p.plan.Description, p.version, stamp, "local-owner", p.id, *p.input.ExpectedRevision)
			if err != nil {
				return err
			}
		}
		if err := p.publish(); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO integration_skill_versions(id,skill_id,version,name,description,storage_path,content_sha256,file_count,expanded_bytes,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, p.versionID, p.id, p.version, p.plan.Name, p.plan.Description, p.absoluteTarget(), p.plan.SHA256, len(p.plan.Files), p.plan.ExpandedBytes, stamp)
		if err != nil {
			return publicWriteError(err)
		}
		out, err = readRecord(ctx, tx, "skills", p.id)
		return err
	})
	var unknown *sqlite.CommitError
	p.retain = err == nil || errors.As(err, &unknown)
	return out, err
}
