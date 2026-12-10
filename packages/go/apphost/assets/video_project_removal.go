package assets

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// CheckVideoProjectRemoval permits only this project's own timeline/project
// pins. Other live/prepared uses must settle before its source deletion.
func (s *Store) CheckVideoProjectRemoval(ctx context.Context, owner, project string) error {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM visual_assets a WHERE a.owner_user_id=? AND a.video_editor_project_id=? AND (
 EXISTS(SELECT 1 FROM asset_reference_pins p JOIN asset_reference_sets r ON r.id=p.reference_set_id WHERE p.asset_id=a.id AND NOT(r.owner_user_id=? AND r.service_id='video' AND r.resource_kind IN ('project','timeline') AND r.resource_id=?))
 OR EXISTS(SELECT 1 FROM asset_prepared_pins p WHERE p.asset_id=a.id))`, owner, project, owner, project).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return referenceError("asset_in_use", "项目素材仍被其他资源引用")
	}
	return nil
}

// FinalizeVideoProjectRemoval consumes the owning provider's two committed
// empty reference decisions, and journals physical originals through Assets.
func (s *Store) FinalizeVideoProjectRemoval(ctx context.Context, owner, project string, projectRevision, timelineRevision int64) error {
	if owner == "" || !referenceID.MatchString(project) || projectRevision < 1 || timelineRevision < 1 {
		return referenceError("project_removal_invalid", "项目删除范围无效")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for kind, expected := range map[string]int64{"project": projectRevision, "timeline": timelineRevision} {
			var deleted bool
			var actual int64
			if err := tx.QueryRowContext(ctx, `SELECT resource_revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='video' AND resource_kind=? AND resource_id=?`, owner, kind, project).Scan(&actual, &deleted); err != nil || !deleted || actual != expected {
				return referenceError("project_removal_unconfirmed", "项目删除回执尚未确认")
			}
			var pending int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id IN (SELECT id FROM asset_reference_sets WHERE owner_user_id=? AND service_id='video' AND resource_kind=? AND resource_id=?) AND state='prepared'`, owner, owner, kind, project).Scan(&pending); err != nil {
				return err
			}
			if pending > 0 {
				return referenceError("project_removal_unconfirmed", "项目仍有未确认素材变更")
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+assetColumns+` FROM visual_assets WHERE owner_user_id=? AND video_editor_project_id=? ORDER BY id`, owner, project)
		if err != nil {
			return err
		}
		files := []Asset{}
		for rows.Next() {
			a, e := scanAsset(rows)
			if e != nil {
				rows.Close()
				return e
			}
			if a.ProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
				rows.Close()
				return referenceError("asset_scope_conflict", "项目原件归属冲突")
			}
			files = append(files, a)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, a := range files {
			if err = protectDeletion(ctx, tx, a.ID); err != nil {
				return err
			}
			if err = scheduleDeletion(ctx, tx, a); err != nil {
				return err
			}
			if _, err = videoArchiveWrite(ctx, tx, `DELETE FROM visual_assets WHERE owner_user_id=? AND id=? AND video_editor_project_id=?`, owner, a.ID, project); err != nil {
				return err
			}
		}
		return nil
	})
}
