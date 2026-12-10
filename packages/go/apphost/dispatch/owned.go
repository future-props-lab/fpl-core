package dispatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// IssuePermit is a process-local capability for this admission only. Copies
// share one state, so neither copying nor retrying can issue a phase twice.
// A persisted row, imported record or uncertain COMMIT cannot recreate it.
type IssuePermit struct{ state *issuePermitState }
type issuePermitState struct {
	mu                         sync.Mutex
	store                      *Store
	original                   Record
	uploadIssued, submitIssued bool
}

func (*IssuePermit) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("调用执行许可不能序列化")
}

// AdmitOwned commits the dispatch and provider changes in one short transaction.
// apply runs only for a new admission, with the same transaction as AdmitTx.
// No permission escapes until COMMIT has positively returned success. Callers
// must not perform network or other external side effects from apply.
func (s *Store) AdmitOwned(ctx context.Context, owner, id, fingerprint string, envelope Envelope, apply func(*sql.Tx, Record) error) (Record, *IssuePermit, error) {
	var record Record
	var created bool
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		record, created, err = AdmitTx(ctx, tx, owner, id, fingerprint, envelope)
		if err != nil || !created {
			return err
		}
		snapshot, err := snapshotOwnedAdmission(record, Admission{Owner: owner, ID: id, Fingerprint: fingerprint, Envelope: envelope})
		if err != nil {
			return err
		}
		if apply != nil {
			if err := apply(tx, record); err != nil {
				return err
			}
		}
		record, err = readOwnedAdmission(ctx, tx, snapshot)
		return err
	})
	if err != nil || !created {
		return record, nil, err
	}
	permit, err := s.mintIssuePermit(record)
	return record, permit, err
}

func (p *issuePermitState) matches(record Record) bool {
	expected := p.original
	if record.ID != expected.ID || record.Owner != expected.Owner || record.Fingerprint != expected.Fingerprint || record.Envelope.Schema != 2 {
		return false
	}
	actual := record.Envelope
	wanted := expected.Envelope
	// A confirmed immutable upload is the sole permitted input evolution.
	if wanted.Input.Bytes > 0 && actual.ResourceID != "" {
		wanted.ResourceID = actual.ResourceID
		wanted.Request.ResourceIDs = []string{actual.ResourceID}
	}
	actual.Value = nil
	wanted.Value = nil
	a, ea := json.Marshal(actual)
	b, eb := json.Marshal(wanted)
	return ea == nil && eb == nil && bytes.Equal(a, b)
}

// StartOwned may continue an acknowledged upload from this same live permit,
// but never resends an attempted upload or task submission. A lost submission
// acknowledgement is reconciled through FindTask, including on repeated calls.
func (r Runner) StartOwned(ctx context.Context, session string, permit *IssuePermit, content []byte) (Record, error) {
	if r.Store == nil || r.Core == nil || permit == nil || permit.state == nil || permit.state.store != r.Store {
		return Record{}, fault.New(409, "dispatch_permit_required", "只有本次新调用的执行许可可以启动工作")
	}
	p := permit.state
	p.mu.Lock()
	defer p.mu.Unlock()
	original := p.original
	record, err := r.Store.Get(ctx, original.Owner, original.ID)
	if err != nil {
		return record, err
	}
	for {
		if record.Status == "erased" {
			return record, fault.New(410, "dispatch_result_erased", "此调用所属内容已永久删除")
		}
		if !p.matches(record) || record.Envelope.Request.ApplicationID != r.Core.ApplicationID() {
			return record, fault.New(409, "dispatch_scope_conflict", "调用范围与本次执行许可不符")
		}
		if err := ctx.Err(); err != nil {
			return record, err
		}
		switch record.Status {
		case "completed", "bound":
			return record, nil
		case "uploading", "sending":
			record, err = r.Reconcile(ctx, session, original.Owner, original.ID)
			if err != nil {
				return record, err
			}
		case "prepared":
			if record.Envelope.Input.Bytes > 0 && record.Envelope.ResourceID == "" {
				if p.uploadIssued {
					return record, unknown("原上传阶段未确认，不能重新发出")
				}
				input := record.Envelope.Input
				sum := sha256.Sum256(content)
				if int64(len(content)) != input.Bytes || hex.EncodeToString(sum[:]) != input.SHA256 {
					return record, fault.New(409, "input_conflict", "输入内容与原调用不匹配")
				}
				// Consume before the phase transaction: an uncertain COMMIT must never
				// grant a second attempt even if a later read still sees prepared.
				p.uploadIssued = true
				record, err = r.Store.BeginUpload(ctx, original.Owner, original.ID)
				if err != nil {
					return record, err
				}
				resource, err := r.Core.PutResource(ctx, session, input.Name, input.MIME, content)
				if err != nil {
					return record, unknown("输入上传结果未确认，请查询原调用；没有自动重新上传")
				}
				record, err = r.Store.BindResource(ctx, original.Owner, original.ID, resource)
				if err != nil {
					return record, err
				}
				continue
			}
			if p.submitIssued {
				return record, unknown("原提交阶段未确认，不能重新发出")
			}
			p.submitIssued = true
			record, err = r.Store.BeginSubmit(ctx, original.Owner, original.ID)
			if err != nil {
				return record, err
			}
			task, err := r.Core.Submit(ctx, session, record.Envelope.Request)
			if err != nil {
				return record, unknown("Core 提交结果未确认，请查询原调用；没有自动重新提交")
			}
			return r.Store.BindTask(ctx, original.Owner, original.ID, task)
		default:
			return record, unknown("调用阶段需要显式核对")
		}
	}
}
