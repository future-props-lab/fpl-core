package custody

import (
	"context"
	"os"
)

// UnpreparedSummary is a read-only maintenance report, never a continuation
// permit. It has no owner/UUID/source path and cannot be passed to Resume.
type UnpreparedSummary struct {
	Fingerprint          string `json:"fingerprint"`
	StageInventorySHA256 string `json:"stage_inventory_sha256"`
	OriginalNotPrepared  bool   `json:"original_not_prepared"`
}

func (s *Store) InspectUnprepared(ctx context.Context, owner, request string) (UnpreparedSummary, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out UnpreparedSummary
	if s.closed {
		return out, os.ErrClosed
	}
	if s.uncertain.Load() {
		return out, pendingResume()
	}
	r, fp, e := s.unpreparedInput(ctx, owner, request)
	if e != nil {
		return out, e
	}
	release, e := s.blobs.Acquire(ctx, r.Owner+":"+r.SHA256)
	if e != nil {
		return out, e
	}
	defer release()
	_, again, e := s.unpreparedInput(ctx, owner, request)
	if e != nil {
		return out, e
	}
	if again != fp {
		return out, pendingResume()
	}
	if e = s.pendingBlob(ctx, r); e != nil {
		return out, e
	}
	var active int
	if e = s.db.QueryRowContext(ctx, `SELECT count(*) FROM custody_unprepared_resumes WHERE owner=? AND request_id=? AND state<>'aborted'`, owner, request).Scan(&active); e != nil {
		return out, e
	}
	if active != 0 {
		return out, pendingResume()
	}
	absence, e := s.originals.OriginalStageAbsence(ctx, owner, request, r.SHA256)
	if e != nil {
		return out, e
	}
	return UnpreparedSummary{fp, absence, true}, ctx.Err()
}
