package projectcertification

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Schema is appended under a new migration ID by each owning workshop. Historical
// Python authority/audit_proof receipts are preserved and never repurposed.
const Schema = `CREATE TABLE project_certification_events (
 owner_user_id TEXT NOT NULL, request_id TEXT NOT NULL, fingerprint TEXT NOT NULL,
 actor_account_id TEXT NOT NULL, actor_session_digest TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('visual','galgame')), project_id TEXT NOT NULL,
 event_type TEXT NOT NULL CHECK(event_type='project.certification.updated'),
 before_official INTEGER NOT NULL CHECK(before_official IN (0,1)),
 after_official INTEGER NOT NULL CHECK(after_official IN (0,1)),
 expected_revision INTEGER NOT NULL CHECK(expected_revision>=0),
 result_revision INTEGER NOT NULL CHECK(result_revision=expected_revision+1),
 created_at TEXT NOT NULL, PRIMARY KEY(owner_user_id,request_id)
); CREATE INDEX project_certification_events_project ON project_certification_events(owner_user_id,kind,project_id,result_revision);`

func fingerprint(c Command) string {
	// A newly authenticated session of the same actor may reconcile an old result.
	// The original session digest remains in the immutable audit event.
	raw, _ := json.Marshal([]any{c.OwnerID, c.ActorID, c.Kind, c.ProjectID, c.IsOfficial, c.ExpectedRevision})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Existing checks receipt identity only. The caller must also load the owned
// project and reject a receipt superseded by a later project revision.
func Existing(ctx context.Context, tx *sql.Tx, c Command) (Result, bool, error) {
	if err := c.Validate(); err != nil {
		return Result{}, false, err
	}
	var result Result
	var stored, actor, kind string
	var expected int64
	err := tx.QueryRowContext(ctx, `SELECT fingerprint,project_id,after_official,result_revision,actor_account_id,kind,expected_revision FROM project_certification_events WHERE owner_user_id=? AND request_id=?`, c.OwnerID, c.RequestID).Scan(&stored, &result.ID, &result.IsOfficial, &result.Revision, &actor, &kind, &expected)
	if errors.Is(err, sql.ErrNoRows) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	if stored != fingerprint(c) {
		return Result{}, false, fault.New(409, "project_certification_receipt_conflict", "操作标识已用于不同的认证请求")
	}
	if result.ID != c.ProjectID || result.IsOfficial != c.IsOfficial || result.Revision != c.ExpectedRevision+1 || expected != c.ExpectedRevision || actor != c.ActorID || kind != c.Kind {
		return Result{}, false, fault.New(503, "project_certification_receipt_invalid", "认证回执不完整，请保留操作标识后检查存储")
	}
	return result, true, nil
}

// Record runs on the same caller-owned transaction as the project CAS. If audit
// insertion fails the caller must roll back the whole transaction.
func Record(ctx context.Context, tx *sql.Tx, c Command, before bool, result Result, at time.Time) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if result.ID != c.ProjectID || result.IsOfficial != c.IsOfficial || result.Revision != c.ExpectedRevision+1 || at.IsZero() {
		return fault.New(422, "invalid_certification_result", "认证结果与请求不一致")
	}
	session := sha256.Sum256([]byte(c.SessionID))
	written, err := tx.ExecContext(ctx, `INSERT INTO project_certification_events(owner_user_id,request_id,fingerprint,actor_account_id,actor_session_digest,kind,project_id,event_type,before_official,after_official,expected_revision,result_revision,created_at) VALUES(?,?,?,?,?,?,?,'project.certification.updated',?,?,?,?,?)`, c.OwnerID, c.RequestID, fingerprint(c), c.ActorID, hex.EncodeToString(session[:]), c.Kind, c.ProjectID, before, result.IsOfficial, c.ExpectedRevision, result.Revision, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	count, err := written.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fault.New(503, "project_certification_audit_failed", "认证审计未能保存，项目修改已回滚")
	}
	return nil
}
