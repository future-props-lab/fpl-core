package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func missingSkill(err error) bool {
	var problem *fault.Error
	return errors.As(err, &problem) && problem.Status == 404
}

// Only explicit, account-owned deletion receipts may resume cleanup. Reads and
// normal Open never scan/delete old or unexplained version directories.
func (s *Store) deleteSkill(ctx context.Context, id string, expected int64) error {
	if !validSkillSegment(id) || expected < 0 {
		return fault.New(422, "invalid_integration", "Skill 标识或修订无效")
	}
	release, err := s.skillOperations.Acquire(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	receipt, err := s.readSkillCleanup(id, expected)
	if err != nil {
		return err
	}
	current, err := s.Record(ctx, "skills", id)
	if err != nil && !missingSkill(err) {
		return err
	}
	if missingSkill(err) {
		if receipt == nil {
			return err
		}
		if receipt.State == "complete" {
			return nil
		}
		return s.finishSkillCleanup(ctx, *receipt)
	}
	if receipt != nil && receipt.State == "complete" {
		return fault.New(409, "skill_identity_reused", "Skill 已重新出现，旧删除回执不会删除新内容")
	}
	if err = checkIntegrationRevision(current, expected, false); err != nil {
		return err
	}
	created, ok := current["created_at"].(string)
	if !ok {
		return fault.New(503, "integration_corrupt", "Skill 创建字段不可读")
	}
	if receipt == nil {
		receipt = &skillCleanupReceipt{Version: 1, ID: id, ExpectedRevision: expected, CreatedAt: created, State: "pending"}
	}
	if receipt.CreatedAt != created {
		return fault.New(409, "skill_identity_reused", "Skill 身份已改变，未复用旧清理回执")
	}
	if err = s.writeSkillCleanup(ctx, *receipt); err != nil {
		return err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		fresh, err := readRecord(ctx, tx, "skills", id)
		if err != nil {
			return err
		}
		if err = checkIntegrationRevision(fresh, expected, false); err != nil {
			return err
		}
		if fresh["created_at"] != receipt.CreatedAt {
			return fault.New(409, "skill_identity_reused", "Skill 身份已改变")
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM integration_skills WHERE owner_user_id=? AND id=? AND revision=?`, "local-owner", id, expected)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(409, "revision_conflict", "Skill 已更新")
		}
		return nil
	})
	if err != nil {
		return err
	} // In particular, unknown COMMIT leaves every original.
	return s.finishSkillCleanup(ctx, *receipt)
}
func (s *Store) finishSkillCleanup(ctx context.Context, receipt skillCleanupReceipt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The resource lock prevents an older preparation recreating this tree after
	// confirmed deletion. Rooted removal never follows links or touches siblings.
	if err := privatefile.RemoveDirectory(s.root, "accounts/local-owner/integrations/skills/"+receipt.ID); err != nil {
		return errors.Join(fault.New(503, "skill_cleanup_pending", "Skill 记录已删除，原件清理待恢复；请保留窗口并重试"), err)
	}
	receipt.State = "complete"
	return s.writeSkillCleanup(ctx, receipt)
}
