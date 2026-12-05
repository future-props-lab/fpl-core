package custody

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

const resumeSQL = `
CREATE TABLE custody_archive_only_blobs(
 owner TEXT NOT NULL,sha256 TEXT NOT NULL,asset_id TEXT NOT NULL,policy TEXT NOT NULL CHECK(policy='opaque-original-v1'),binding_sha256 TEXT NOT NULL,
 PRIMARY KEY(owner,sha256), FOREIGN KEY(owner,sha256) REFERENCES custody_blobs(owner,sha256) ON DELETE RESTRICT
);
CREATE TABLE custody_unprepared_resumes(
 owner TEXT NOT NULL,request_id TEXT NOT NULL,fingerprint TEXT NOT NULL,nonce TEXT NOT NULL,
 absence_sha256 TEXT NOT NULL,state TEXT NOT NULL CHECK(state IN('issued','aborted','copying','prepared','committed')),
 PRIMARY KEY(owner,request_id,nonce),
 FOREIGN KEY(owner,request_id) REFERENCES custody_imports(owner,request_id) ON DELETE RESTRICT
);
CREATE UNIQUE INDEX custody_unprepared_one_active ON custody_unprepared_resumes(owner,request_id) WHERE state<>'aborted';
`

// UnpreparedPermit exists only in this process after a stopped exclusive audit.
// Issuance persists a nonce, never a lease reconstructible from a report/receipt.
// Close before use records positive non-dispatch; a crash/unknown claim remains
// pending forever until a separate reconciliation protocol proves its outcome.
type UnpreparedPermit struct {
	store                       *Store
	input                       ImportRequest
	fingerprint, nonce, absence string
	used                        atomic.Bool
}

func (*UnpreparedPermit) String() string {
	return "custody.UnpreparedPermit(private one-use continuation)"
}
func (p *UnpreparedPermit) Fingerprint() string {
	if p == nil {
		return ""
	}
	return p.fingerprint
}
func pendingResume() error {
	return fault.New(409, "custody_resume_unconfirmed", "迁入准备或续接未确认，不能重新取得复制权")
}

func (s *Store) unpreparedInput(ctx context.Context, owner, request string) (ImportRequest, string, error) {
	var r ImportRequest
	var raw []byte
	var fp, state string
	var asset, key sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT input,fingerprint,state,stage_asset_id,stage_storage_key FROM custody_imports WHERE owner=? AND request_id=?`, owner, request).Scan(&raw, &fp, &state, &asset, &key)
	if err != nil {
		return r, "", err
	}
	if state != "admitted" || asset.Valid || key.Valid || digest(raw) != fp || json.Unmarshal(raw, &r) != nil || r.Owner != owner || r.RequestID != request {
		return r, "", pendingResume()
	}
	_, actual, canonical, err := r.freeze()
	if err != nil || actual != fp || !bytes.Equal(raw, canonical) {
		return r, "", pendingResume()
	}
	var n int
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM custody_aliases WHERE owner=? AND asset_id=?)+(SELECT count(*) FROM custody_holds WHERE owner=? AND asset_id=?)`, owner, r.AssetID, owner, r.AssetID).Scan(&n)
	if err != nil {
		return r, "", err
	}
	if n != 0 {
		return r, "", pendingResume()
	}
	return r, fp, nil
}

// AuditUnprepared never opens the Source or modifies old admissions. It requires
// the exact original admitted input, no publication and a complete unchanged
// stage inventory. It persists continuation intent before returning live power.
func (s *Store) AuditUnprepared(ctx context.Context, owner, request string) (*UnpreparedPermit, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, os.ErrClosed
	}
	if s.uncertain.Load() {
		return nil, pendingResume()
	}
	r, fp, err := s.unpreparedInput(ctx, owner, request)
	if err != nil {
		return nil, err
	}
	release, err := s.blobs.Acquire(ctx, r.Owner+":"+r.SHA256)
	if err != nil {
		return nil, err
	}
	defer release()
	r, again, err := s.unpreparedInput(ctx, owner, request)
	if err != nil || again != fp {
		return nil, errors.Join(pendingResume(), err)
	}
	if err = s.pendingBlob(ctx, r); err != nil {
		return nil, err
	}
	absence, err := s.originals.OriginalStageAbsence(ctx, owner, request, r.SHA256)
	if err != nil {
		return nil, err
	}
	nonce := uuid.NewString()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var n int
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM custody_unprepared_resumes WHERE owner=? AND request_id=? AND state<>'aborted'`, owner, request).Scan(&n); e != nil {
			return e
		}
		if n != 0 {
			return pendingResume()
		}
		return writeOne(ctx, tx, `INSERT INTO custody_unprepared_resumes(owner,request_id,fingerprint,nonce,absence_sha256,state) VALUES(?,?,?,?,?,'issued')`, owner, request, fp, nonce, absence)
	})
	if err != nil {
		return nil, err
	}
	return &UnpreparedPermit{store: s, input: r, fingerprint: fp, nonce: nonce, absence: absence}, nil
}
func (p *UnpreparedPermit) Close() error {
	if p == nil || p.store == nil || !p.used.CompareAndSwap(false, true) {
		return nil
	}
	s := p.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return os.ErrClosed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		return writeOne(ctx, tx, `UPDATE custody_unprepared_resumes SET state='aborted' WHERE owner=? AND request_id=? AND fingerprint=? AND nonce=? AND state='issued'`, p.input.Owner, p.input.RequestID, p.fingerprint, p.nonce)
	})
}

// ResumeUnprepared is the only explicit continuation. Ordinary Import retries
// remain read-only. The old request/UUID/input bytes are retained unchanged.
func (s *Store) ResumeUnprepared(ctx context.Context, p *UnpreparedPermit, input ImportRequest, source *os.File) (Receipt, error) {
	if p == nil || p.store != s {
		return Receipt{}, pendingResume()
	}
	r, fp, _, err := input.freeze()
	if err != nil || fp != p.fingerprint {
		return Receipt{}, errors.Join(pendingResume(), err)
	}
	if err = ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if !p.used.CompareAndSwap(false, true) {
		return Receipt{}, pendingResume()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Receipt{}, os.ErrClosed
	}
	if s.uncertain.Load() {
		return Receipt{}, pendingResume()
	}
	return s.importAdmitted(ctx, r, fp, source, true, func() error {
		actual, current, e := s.unpreparedInput(ctx, r.Owner, r.RequestID)
		if e != nil || current != fp || actual.SHA256 != r.SHA256 {
			return errors.Join(pendingResume(), e)
		}
		absence, e := s.originals.OriginalStageAbsence(ctx, r.Owner, r.RequestID, r.SHA256)
		if e != nil || absence != p.absence {
			return errors.Join(pendingResume(), e)
		}
		return s.transaction(ctx, func(tx *sql.Tx) error {
			return writeOne(ctx, tx, `UPDATE custody_unprepared_resumes SET state='copying' WHERE owner=? AND request_id=? AND fingerprint=? AND nonce=? AND absence_sha256=? AND state='issued'`, r.Owner, r.RequestID, fp, p.nonce, p.absence)
		})
	})
}
func updateResumeState(ctx context.Context, tx *sql.Tx, r ImportRequest, fp, from, to string) error {
	result, err := tx.ExecContext(ctx, `UPDATE custody_unprepared_resumes SET state=? WHERE owner=? AND request_id=? AND fingerprint=? AND state=?`, to, r.Owner, r.RequestID, fp, from)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n > 1 {
		return errors.Join(fmt.Errorf("续接状态写入未确认"), err)
	}
	if n == 0 {
		var active int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM custody_unprepared_resumes WHERE owner=? AND request_id=? AND state<>'aborted'`, r.Owner, r.RequestID).Scan(&active); err != nil {
			return err
		}
		if active != 0 {
			return pendingResume()
		}
	}
	return nil
}
