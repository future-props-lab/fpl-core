package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
)

func (s *Store) updateSkill(ctx context.Context, change integrations.Change) (map[string]any, error) {
	if change.Action != "update" || change.Skill == nil || change.Expected < 0 || !skillVersionPattern.MatchString(change.Skill.DefaultVersion) {
		return nil, fault.New(422, "invalid_integration", "Skill 配置无效")
	}
	var out map[string]any
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := readRecord(ctx, tx, "skills", change.ID)
		if err != nil {
			return err
		}
		revision, ok := current["revision"].(int64)
		if !ok {
			return fault.New(503, "integration_corrupt", "Skill 修订字段不可读")
		}
		if revision != change.Expected || revision == math.MaxInt64 {
			raw, _ := json.Marshal(current)
			return &fault.Error{Status: 409, Code: "revision_conflict", Detail: "Skill 配置已发生变化，请核对后重试", Current: raw}
		}
		var exists int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM integration_skill_versions WHERE skill_id=? AND version=?`, change.ID, change.Skill.DefaultVersion).Scan(&exists); err != nil {
			return err
		}
		if exists != 1 {
			return fault.New(404, "not_found", "Skill 版本不存在")
		}
		query := `UPDATE integration_skills SET enabled=?,default_version=?,revision=revision+1,updated_at=?`
		args := []any{change.Skill.Enabled, change.Skill.DefaultVersion, s.now().UTC().Format("2006-01-02 15:04:05.000000")}
		if change.Skill.Tags != nil {
			tags, err := json.Marshal(*change.Skill.Tags)
			if err != nil {
				return err
			}
			query += ",tags=?"
			args = append(args, string(tags))
		}
		query += " WHERE owner_user_id=? AND id=? AND revision=?"
		args = append(args, "local-owner", change.ID, change.Expected)
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(409, "revision_conflict", "Skill 配置已更新")
		}
		out, err = readRecord(ctx, tx, "skills", change.ID)
		return err
	})
	return out, err
}
