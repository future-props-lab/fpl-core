package migrationassets

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/google/uuid"
)

// ResumeUnprepared explicitly audits one original stable request after the full
// archive gate, then continues normal quarantine copying. No report grants power.
func (s *Service) ResumeUnprepared(ctx context.Context, plan sourceimport.AssetsPlan, approved sourceimport.AssetsReadRequest, maximum int64, request string) (Result, error) {
	id, e := uuid.Parse(request)
	if e != nil || id == uuid.Nil || id.String() != request {
		return Result{}, invalid("需明确规范的原稳定请求编号")
	}
	return s.run(ctx, plan, approved, maximum, request, false)
}
func preflightContinuation(ctx context.Context, bound sourceimport.AssetsCustodySource, maximum int64, t *target, request string) (selected sourceimport.AssetsCustodyInput, resultErr error) {
	found := false
	err := bound.VisitCustodyInputs(ctx, maximum, func(in sourceimport.AssetsCustodyInput) error {
		if in.RequestID != request {
			return nil
		}
		if found {
			return invalid("计划中的稳定请求重复")
		}
		found = true
		selected = in
		receipt, exists, e := t.LookupCustody(ctx, in)
		if e != nil {
			return e
		}
		if !exists || receipt.State != "admitted" && receipt.State != "committed" {
			return invalid("所选原件不是当前计划的已确认或可审计admitted输入")
		}
		return nil
	})
	if err != nil {
		return selected, err
	}
	if !found {
		return selected, invalid("原稳定请求不属于本次可信计划")
	}
	return selected, nil
}

// UnpreparedAudit describes only the stopped target's negative staging facts.
// It cannot restore or serialize a live custody permit.
type UnpreparedAudit struct {
	Fingerprint          string `json:"fingerprint"`
	StageInventorySHA256 string `json:"stage_inventory_sha256"`
	OriginalNotPrepared  bool   `json:"original_not_prepared"`
}

func (s *Service) AuditUnprepared(ctx context.Context, plan sourceimport.AssetsPlan, approved sourceimport.AssetsReadRequest, maximum int64, request string) (UnpreparedAudit, Result, error) {
	id, e := uuid.Parse(request)
	if e != nil || id == uuid.Nil || id.String() != request {
		return UnpreparedAudit{}, Result{}, invalid("需明确规范的原稳定请求编号")
	}
	r, e := s.run(ctx, plan, approved, maximum, request, true)
	if e != nil {
		return UnpreparedAudit{}, r, e
	}
	if r.audit == nil {
		return UnpreparedAudit{}, r, invalid("未确认admitted审计")
	}
	return *r.audit, r, nil
}
