package assets

import (
	"context"
	"database/sql"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// VisualCleanupFile is an outcome, never permission to remove an original.
// The caller owns the durable card-cleanup request and its pending reservation.
type VisualCleanupFile struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Revision int64  `json:"revision"`
	ByteSize int64  `json:"byte_size"`
	Kind     string `json:"media_kind"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
}

// RemoveVisualCardFile performs the exact revision decision in the same
// transaction as the ordinary, recoverable file-deletion journal. Referenced
// originals, other workshop placements and changed versions are retained.
// Imported original bytes retain the existing immutable-custody semantics.
func (s *Store) RemoveVisualCardFile(ctx context.Context, owner, id string, expected int64, fresh func(context.Context) error) (out VisualCleanupFile, err error) {
	if s.policies["visual"] == nil || fresh == nil || expected < 0 || !segment(owner) || !segment(id) {
		return out, fault.New(422, "visual_card_cleanup_invalid", "清理需要原账号、文件版本及视觉提供方授权")
	}
	out = VisualCleanupFile{ID: id, Revision: expected, Kind: "unknown", Status: "deleted", Reason: "文件已不存在"}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if e := fresh(ctx); e != nil {
			return e
		}
		a, e := describe(ctx, tx, owner, id)
		if e != nil {
			var p *fault.Error
			if errors.As(e, &p) && p.Status == 404 {
				return fresh(ctx)
			}
			return e
		}
		out = VisualCleanupFile{ID: id, Title: a.DisplayName, Revision: a.Revision, ByteSize: a.ByteSize, Kind: a.Kind, Status: "skipped"}
		switch {
		case a.GalgameProjectID.Valid || a.VideoProjectID.Valid || a.MotionProjectID.Valid:
			out.Reason = "文件归其他工坊管理"
			return fresh(ctx)
		case a.Revision != expected:
			out.Reason = "文件版本已变化"
			return fresh(ctx)
		}
		if e = protectDeletion(ctx, tx, id); e != nil {
			var p *fault.Error
			if errors.As(e, &p) && p.Code == "asset_in_use" {
				out.Reason = p.Detail
				return fresh(ctx)
			}
			return e
		}
		if e = fresh(ctx); e != nil {
			return e
		}
		if e = scheduleDeletion(ctx, tx, a); e != nil {
			return e
		}
		result, e := tx.ExecContext(ctx, "DELETE FROM visual_assets WHERE owner_user_id=? AND id=? AND revision=?", owner, id, expected)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return fault.New(409, "visual_card_cleanup_changed", "文件清理结果尚未确认")
		}
		out.Status = "deleted"
		out.Reason = ""
		return fresh(ctx)
	})
	if err != nil {
		return VisualCleanupFile{}, err
	}
	return out, nil
}
