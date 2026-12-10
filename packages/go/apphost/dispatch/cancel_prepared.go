package dispatch

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// CancelPrepared joins an owning provider's queue cancellation with its local
// dispatch. Only the exact prepared, task-unbound record is eligible. Sending,
// uploaded or bound work must be checked by its execution owner. The provider
// must prove native ownership and its unissued business state; a restored record
// or schema number alone is not that proof.
// apply performs only business SQL on this same transaction, never network IO.
func (s *Store) CancelPrepared(ctx context.Context, expected Record, apply func(*sql.Tx, Record) error) (Record, error) {
	if s == nil || s.db == nil {
		return Record{}, fault.New(503, "dispatch_unavailable", "调用存储未连接")
	}
	if !emptyCancelValue(expected.Envelope.Value) || expected.Envelope.ResourceID != "" {
		return Record{}, cancelConflict()
	}
	snapshot, err := snapshotOwnedAdmission(expected, Admission{Owner: expected.Owner, ID: expected.ID, Fingerprint: expected.Fingerprint, Envelope: expected.Envelope})
	if err != nil {
		return Record{}, err
	}
	var result Record
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := readOwnedAdmission(ctx, tx, snapshot)
		if err != nil {
			return err
		}
		if apply != nil {
			if err := apply(tx, current); err != nil {
				return err
			}
		}
		if _, err := readOwnedAdmission(ctx, tx, snapshot); err != nil {
			return err
		}
		proof, err := makeCancellationProof(current, "", nil)
		if err != nil {
			return err
		}
		envelope := current.Envelope
		envelope.Value = proof
		raw, err := json.Marshal(envelope)
		if err != nil {
			return err
		}
		written, err := tx.ExecContext(ctx, `UPDATE dispatch SET status='cancelled',result=? WHERE id=? AND owner=? AND fingerprint=? AND status='prepared' AND task_id IS NULL`, string(raw), current.ID, current.Owner, current.Fingerprint)
		if err := wroteOne(written, err); err != nil {
			return err
		}
		result, err = read(tx.QueryRowContext(ctx, `SELECT * FROM dispatch WHERE id=? AND owner=?`, current.ID, current.Owner))
		if err != nil {
			return err
		}
		a, ea := json.Marshal(result.Envelope)
		b, eb := json.Marshal(envelope)
		if result.ID != current.ID || result.Owner != current.Owner || result.Fingerprint != current.Fingerprint || result.Status != "cancelled" || result.TaskID != "" || ea != nil || eb != nil || !bytes.Equal(a, b) || !confirmedUnissuedCancellation(result) {
			return fault.New(409, "dispatch_cancel_conflict", "取消回执未完整写入")
		}
		return nil
	})
	if err != nil {
		return Record{}, err
	}
	return result, nil
}
