package dispatch

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Admission is one child of an application-owned atomic batch. Fingerprint is
// supplied by the owning provider and binds that child's original intent.
type Admission struct {
	Owner, ID, Fingerprint string
	Envelope               Envelope
}

func batchScopeConflict() error {
	return fault.New(409, "dispatch_batch_conflict", "批次需要完整相同范围的全新调用或全部既有回执，不会部分提交或重新领取")
}

// AdmitManyOwned joins 1..9 child admissions and provider apply in ONE short
// transaction. All must be new, or all must already exist. Existing records are
// observation-only: apply is skipped and no permits are returned. Any mixed or
// invalid batch rolls back, including newly inserted children. Only known
// successful COMMIT of the entire new batch creates independent live permits.
// No network or other external side effects may occur in apply.
func (s *Store) AdmitManyOwned(ctx context.Context, admissions []Admission, apply func(*sql.Tx, []Record) error) ([]Record, []*IssuePermit, error) {
	if len(admissions) < 1 || len(admissions) > 9 {
		return nil, nil, batchScopeConflict()
	}
	owner := admissions[0].Owner
	seen := map[string]bool{}
	for _, a := range admissions {
		if a.Owner == "" || a.Owner != owner || seen[a.ID] {
			return nil, nil, batchScopeConflict()
		}
		seen[a.ID] = true
	}
	records := make([]Record, len(admissions))
	snapshots := make([]ownedAdmissionSnapshot, len(admissions))
	created := 0
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for i, a := range admissions {
			var fresh bool
			var err error
			records[i], fresh, err = AdmitTx(ctx, tx, a.Owner, a.ID, a.Fingerprint, a.Envelope)
			if err != nil {
				return err
			}
			if fresh {
				created++
			}
		}
		if created != 0 && created != len(admissions) {
			return batchScopeConflict()
		}
		// Scope follows the immutable stored requests, not a replay caller's
		// mutable Envelope. Legacy/unclassified rows cannot be a new batch permit.
		application, session := records[0].Envelope.Request.ApplicationID, records[0].Envelope.Request.SessionID
		requests := map[string]bool{}
		for _, r := range records {
			request := r.Envelope.Request
			if r.Envelope.Schema != 2 || r.Owner != owner || application == "" || session == "" || request.ApplicationID != application || request.SessionID != session || request.RequestID == "" || requests[request.RequestID] {
				return batchScopeConflict()
			}
			requests[request.RequestID] = true
		}
		if created == 0 {
			return nil
		}
		for i, r := range records {
			var err error
			snapshots[i], err = snapshotOwnedAdmission(r, admissions[i])
			if err != nil {
				return err
			}
		}
		if apply != nil {
			if err := apply(tx, records); err != nil {
				return err
			}
		}
		for i, snapshot := range snapshots {
			var err error
			records[i], err = readOwnedAdmission(ctx, tx, snapshot)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return records, nil, err
	}
	if created == 0 {
		return records, nil, nil
	}
	permits := make([]*IssuePermit, len(records))
	for i, record := range records {
		var err error
		permits[i], err = s.mintIssuePermit(record)
		if err != nil {
			return records, nil, err
		}
	}
	return records, permits, nil
}

// These helpers are shared with single AdmitOwned so a batch cannot drift from
// the same exact post-callback row check and detached permit snapshot rules.
type ownedAdmissionSnapshot struct {
	owner, id, fingerprint string
	envelope               []byte
}

func snapshotOwnedAdmission(record Record, admission Admission) (ownedAdmissionSnapshot, error) {
	expected := admission.Envelope
	expected.Schema = 2
	if err := expected.Request.Normalize(); err != nil {
		return ownedAdmissionSnapshot{}, err
	}
	raw, err := json.Marshal(expected)
	if err != nil {
		return ownedAdmissionSnapshot{}, err
	}
	actual, err := json.Marshal(record.Envelope)
	if err != nil {
		return ownedAdmissionSnapshot{}, err
	}
	snapshot := ownedAdmissionSnapshot{admission.Owner, admission.ID, admission.Fingerprint, raw}
	if record.Owner != admission.Owner || record.ID != admission.ID || record.Fingerprint != admission.Fingerprint || record.Status != "prepared" || record.TaskID != "" || !bytes.Equal(raw, actual) {
		return snapshot, fault.New(409, "dispatch_scope_conflict", "调用写入与原冻结范围不符")
	}
	return snapshot, nil
}
func readOwnedAdmission(ctx context.Context, tx *sql.Tx, expected ownedAdmissionSnapshot) (Record, error) {
	record, err := read(tx.QueryRowContext(ctx, "SELECT * FROM dispatch WHERE id=? AND owner=?", expected.id, expected.owner))
	if err != nil {
		return record, err
	}
	raw, err := json.Marshal(record.Envelope)
	if err != nil {
		return record, err
	}
	if record.ID != expected.id || record.Owner != expected.owner || record.Fingerprint != expected.fingerprint || record.Status != "prepared" || record.TaskID != "" || !bytes.Equal(expected.envelope, raw) {
		return record, fault.New(409, "dispatch_scope_conflict", "业务事务改变了原调用范围")
	}
	return record, nil
}
func (s *Store) mintIssuePermit(record Record) (*IssuePermit, error) {
	raw, err := json.Marshal(record.Envelope)
	if err != nil {
		return nil, err
	}
	frozen := record
	frozen.Envelope = Envelope{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&frozen.Envelope); err != nil {
		return nil, err
	}
	return &IssuePermit{state: &issuePermitState{store: s, original: frozen}}, nil
}
