package custody

import (
	"context"
	"database/sql"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"os"
)

// ImportQuarantined preserves historical bytes without parsing or normalizing
// their format. Opaque physical records require independent byte-preserving
// validation before a later provider projection/read can be considered.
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
	opaque, err := archiveBlobPolicy(ctx, db, owner, sha, physical, kind)
	if err != nil {
		return err
	}
	if opaque {
		a, err := aliasFrom(ctx, db, owner, id)
		if err != nil {
			return err
		}
		if _, err = originalValidation(ctx, db, a); errors.Is(err, sql.ErrNoRows) {
			return fault.New(403, "custody_archive_only", "逐字隔离原件尚未通过活跃内容核验，不能投影或预览")
		} else if err != nil {
			return err
		}
	}
	return nil
}
func archiveBlobPolicy(ctx context.Context, db projectionReader, owner, sha, physical, kind string) (bool, error) {
	var policy, binding, recordID string
	err := db.QueryRowContext(ctx, `SELECT policy,binding_sha256,asset_id FROM custody_archive_only_blobs WHERE owner=? AND sha256=?`, owner, sha).Scan(&policy, &binding, &recordID)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	if err == nil && (policy != "opaque-original-v1" || recordID != physical || binding != archivePolicyBinding(owner, sha, physical)) {
		return false, fault.New(409, "custody_archive_policy_conflict", "隔离原件策略事实不符")
	}
	return kind == "opaque" || err == nil, nil
}

func (s *Store) importReceipt(ctx context.Context, r ImportRequest, receipt Receipt, quarantine bool, err error) (Receipt, error) {
	if err != nil || quarantine || receipt.State != "committed" {
		return receipt, err
	}
	probe, e := s.stableDB(ctx)
	if e != nil {
		return receipt, e
	}
	e = rejectOpaque(ctx, probe, r.Owner, r.AssetID)
	return receipt, errors.Join(e, probe.Close())
}

// Sharing bytes never transfers the first alias's MIME/format interpretation to
// another historical alias. Quarantine is monotonic for a shared physical blob;
// this only removes read/project eligibility, never changes old receipts/bytes.
func recordArchivePolicy(ctx context.Context, tx *sql.Tx, owner, sha, id string) error {
	var record, policy, binding string
	err := tx.QueryRowContext(ctx, `SELECT asset_id,policy,binding_sha256 FROM custody_archive_only_blobs WHERE owner=? AND sha256=?`, owner, sha).Scan(&record, &policy, &binding)
	if err == nil {
		if record != id || policy != "opaque-original-v1" || binding != archivePolicyBinding(owner, sha, id) {
			return fault.New(409, "custody_archive_policy_conflict", "隔离原件策略事实不符")
		}
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	return writeOne(ctx, tx, `INSERT INTO custody_archive_only_blobs(owner,sha256,asset_id,policy,binding_sha256) VALUES(?,?,?,'opaque-original-v1',?)`, owner, sha, id, archivePolicyBinding(owner, sha, id))
}
