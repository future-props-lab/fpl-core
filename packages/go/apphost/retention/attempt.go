package retention

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

// PrepareNew owns a fresh request ID. If preparation fails before the caller
// can start its business transaction, release only this unused attempt.
// Operations that carry a stable retry ID use Prepare or PrepareAttempt.
func (s *Source) PrepareNew(ctx context.Context, owner string, change assets.ReferenceChange) (Prepared, error) {
	if change.RequestID != "" {
		return Prepared{}, fault.New(422, "invalid_reference_change", "独立素材准备不能复用已有请求编号")
	}
	change.RequestID = uuid.NewString()
	prepared, err := s.Prepare(ctx, owner, change)
	if err != nil {
		s.AbortOnError(err, prepared)
		return Prepared{}, err
	}
	return prepared, nil
}

// PrepareAttempt keeps every outcome immutable. An explicit retry may use a new
// asset preparation only after the source durably aborted the preceding attempt
// and delivered that abort. An uncertain or committed attempt never advances.
// The caller must bind its operation input and hold its business write gate.
// This function does not execute or replay any business/external operation.
func (s *Source) PrepareAttempt(ctx context.Context, owner string, change assets.ReferenceChange) (Prepared, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner == "" {
		return Prepared{}, fault.New(403, "forbidden", "需要资源所有者")
	}
	canonical, err := s.canonical(change)
	if err != nil {
		return Prepared{}, err
	}
	base := canonical.RequestID
	for attempt := 0; attempt < 128; attempt++ {
		candidate := canonical
		if attempt > 0 {
			candidate.RequestID = uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl-reference-attempt\x00"+s.service+"\x00"+owner+"\x00"+base+"\x00"+strconv.Itoa(attempt))).String()
		}
		digest, err := candidate.Digest()
		if err != nil {
			return Prepared{}, err
		}
		prior, err := s.load(ctx, s.db, owner, candidate.RequestID)
		if err == sql.ErrNoRows {
			return s.prepareLocked(ctx, owner, candidate)
		}
		if err != nil {
			return Prepared{}, err
		}
		if prior.Digest != digest {
			return Prepared{}, fault.New(409, "request_id_conflict", "引用请求 ID 已用于不同修改")
		}
		if prior.State == "preparing" || prior.State == "prepared" {
			return s.prepareLocked(ctx, owner, candidate)
		}
		if prior.State == "abort" {
			if err := s.deliverLocked(ctx, owner, candidate.RequestID); err != nil {
				return Prepared{}, err
			}
			prior, err = s.load(ctx, s.db, owner, candidate.RequestID)
			if err != nil {
				return Prepared{}, err
			}
		}
		if prior.State == "delivered" && !prior.Revision.Valid {
			var raw string
			if err := s.db.QueryRowContext(ctx, "SELECT delivered_result FROM "+s.table+" WHERE owner_user_id=? AND request_id=?", owner, candidate.RequestID).Scan(&raw); err != nil {
				return Prepared{}, err
			}
			var receipt struct {
				State string `json:"state"`
			}
			if json.Unmarshal([]byte(raw), &receipt) == nil && (receipt.State == "aborted" || receipt.State == "not_prepared") {
				continue
			}
		}
		return Prepared{}, fault.New(409, "retention_outcome_conflict", "引用修改结果已经确定，不能作为新尝试执行")
	}
	return Prepared{}, fault.New(409, "retention_attempt_limit", "引用修改尝试过多，请核对故障后使用新的操作编号")
}
