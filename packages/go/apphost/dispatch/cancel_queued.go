package dispatch

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// FinalizeQueuedCancellation consumes only a live SDK queue-only receipt. The
// canonical Core account is explicit: provider owner aliases remain unchanged.
// apply performs the provider's own native ownership/state CAS in this same
// transaction. No network IO is permitted inside it. Unknown COMMIT keeps all
// durable facts and never recreates the consumed in-memory capability.
func (s *Store) FinalizeQueuedCancellation(ctx context.Context, expected Record, account string, receipt client.QueuedCancellation, apply func(*sql.Tx, Record) error) (Record, error) {
	if s == nil || s.db == nil || expected.Status != "bound" || expected.TaskID == "" || !emptyCancelValue(expected.Envelope.Value) || len(expected.Legacy) != 0 {
		return Record{}, cancelConflict()
	}
	snapshot, err := json.Marshal(expected.Envelope)
	if err != nil {
		return Record{}, err
	}
	task, err := receipt.Consume(account, expected.Envelope.Request.ApplicationID, expected.TaskID, expected.Envelope.Request)
	if err != nil {
		return Record{}, cancelConflict()
	}
	proof, err := makeCancellationProof(expected, account, &task)
	if err != nil {
		return Record{}, err
	}
	var result Record
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		readExpected := func() (Record, error) {
			current, err := read(tx.QueryRowContext(ctx, `SELECT * FROM dispatch WHERE id=? AND owner=?`, expected.ID, expected.Owner))
			if err != nil {
				return Record{}, err
			}
			raw, err := json.Marshal(current.Envelope)
			if err != nil || current.ID != expected.ID || current.Owner != expected.Owner || current.Fingerprint != expected.Fingerprint || current.Status != "bound" || current.TaskID != expected.TaskID || len(current.Legacy) != 0 || !bytes.Equal(raw, snapshot) {
				return Record{}, cancelConflict()
			}
			return current, nil
		}
		current, err := readExpected()
		if err != nil {
			return err
		}
		if apply != nil {
			if err = apply(tx, current); err != nil {
				return err
			}
		}
		if _, err = readExpected(); err != nil {
			return err
		}
		envelope := current.Envelope
		envelope.Value = proof
		raw, err := json.Marshal(envelope)
		if err != nil {
			return err
		}
		written, err := tx.ExecContext(ctx, `UPDATE dispatch SET status='cancelled',result=? WHERE id=? AND owner=? AND fingerprint=? AND status='bound' AND task_id=?`, string(raw), current.ID, current.Owner, current.Fingerprint, current.TaskID)
		if err = wroteOne(written, err); err != nil {
			return err
		}
		result, err = read(tx.QueryRowContext(ctx, `SELECT * FROM dispatch WHERE id=? AND owner=?`, current.ID, current.Owner))
		if err != nil {
			return err
		}
		actual, err := json.Marshal(result.Envelope)
		if err != nil || result.ID != current.ID || result.Owner != current.Owner || result.Fingerprint != current.Fingerprint || result.TaskID != current.TaskID || !bytes.Equal(raw, actual) || !confirmedUnissuedCancellation(result) {
			return cancelConflict()
		}
		return nil
	})
	if err != nil {
		return Record{}, err
	}
	return result, nil
}
