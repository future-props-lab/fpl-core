package assets

import (
	"context"
	"database/sql"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// InspectVisualCardFile is a read-only hint, never deletion authority. The
// eventual cleanup rechecks the exact revision and all pins transactionally.
func (s *Store) InspectVisualCardFile(ctx context.Context, owner, id string, fresh func(context.Context) error) (out VisualCleanupFile, err error) {
	if s.policies["visual"] == nil || fresh == nil || !segment(owner) || !segment(id) {
		return out, fault.New(422, "visual_card_cleanup_invalid", "清理预览需要原账号与视觉提供方授权")
	}
	if err = fresh(ctx); err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	a, err := describe(ctx, tx, owner, id)
	if err != nil {
		var p *fault.Error
		if !errors.As(err, &p) || p.Status != 404 {
			return out, err
		}
		out = VisualCleanupFile{ID: id, Kind: "unknown", Status: "deleted", Reason: "文件已不存在"}
	} else {
		out = VisualCleanupFile{ID: id, Title: a.DisplayName, Revision: a.Revision, ByteSize: a.ByteSize, Kind: a.Kind, Status: "ready"}
		if a.GalgameProjectID.Valid || a.VideoProjectID.Valid || a.MotionProjectID.Valid {
			out.Status = "skipped"
			out.Reason = "文件归其他工坊管理"
		} else if err = protectDeletion(ctx, tx, id); err != nil {
			var p *fault.Error
			if !errors.As(err, &p) || p.Code != "asset_in_use" {
				return out, err
			}
			out.Status = "skipped"
			out.Reason = p.Detail
		}
	}
	if err = fresh(ctx); err != nil {
		return VisualCleanupFile{}, err
	}
	return out, tx.Commit()
}
