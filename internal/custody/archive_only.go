package custody

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-kit/fault"
	"os"
)

// ImportQuarantined preserves historical bytes without parsing or normalizing
// their format. Opaque physical records can never be projected/read by an app.
// Repeated imports retain exactly the original receipt and input fingerprint.
func (s *Store) ImportQuarantined(ctx context.Context, r ImportRequest, source *os.File) (Receipt, error) {
	if r.Disposition == Owned {
		return Receipt{}, invalid("逐字隔离归档不能标记当前拥有范围")
	}
	return s.importOriginal(ctx, r, source, true)
}
func archivePolicyBinding(owner, sha, id string) string {
	return digest([]byte("custody-opaque-original-v1\x00" + owner + "\x00" + sha + "\x00" + id))
}
func rejectOpaque(ctx context.Context, db projectionReader, owner, id string) error {
	var kind, sha, physical string
	err := db.QueryRowContext(ctx, `SELECT v.media_kind,b.sha256,b.asset_id FROM custody_aliases a JOIN custody_blobs b ON b.owner=a.owner AND b.sha256=a.blob_sha256 JOIN visual_assets v ON v.id=b.asset_id WHERE a.owner=? AND a.asset_id=?`, owner, id).Scan(&kind, &sha, &physical)
	if err != nil {
		return err
	}
	var policy, binding, recordID string
	err = db.QueryRowContext(ctx, `SELECT policy,binding_sha256,asset_id FROM custody_archive_only_blobs WHERE owner=? AND sha256=?`, owner, sha).Scan(&policy, &binding, &recordID)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && (policy != "opaque-original-v1" || recordID != physical || binding != archivePolicyBinding(owner, sha, physical)) {
		return fault.New(409, "custody_archive_policy_conflict", "隔离原件策略事实不符")
	}
	if kind == "opaque" || err == nil {
		return fault.New(403, "custody_archive_only", "逐字隔离原件尚未通过活跃内容核验，不能投影或预览")
	}
	return nil
}
