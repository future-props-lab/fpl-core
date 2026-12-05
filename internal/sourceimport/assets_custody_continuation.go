package sourceimport

import (
	"context"
	"math"
)

// AssetsCustodyContinuation is an explicit maintenance-only extension. It may
// return true solely for an exact previously audited admitted input backed by a
// private live target permit. Prepared/unknown/rolled-back records stay blocked.
// It is never inferred from a receipt or ordinary Import retry.
type AssetsCustodyContinuation interface {
	ContinueCustody(context.Context, AssetsCustodyInput, AssetsCustodyReceipt) (bool, error)
}

// VisitCustodyInputs verifies the held live source and streams exact derived
// inputs without opening any original. It permits preflight binding of one
// explicitly selected continuation before copying any other missing original.
func (s AssetsCustodySource) VisitCustodyInputs(ctx context.Context, maximum int64, visit func(AssetsCustodyInput) error) error {
	if s.state == nil || maximum <= 0 || maximum == math.MaxInt64 || visit == nil {
		return assetsInvalid()
	}
	v := s.state
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(v.ctx, cancel)
	defer stop()
	v.mu.RLock()
	defer v.mu.RUnlock()
	d := v.plan.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	verify := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if v.verify() != nil || d.verify() != nil {
			return assetsInvalid()
		}
		return nil
	}
	if e := verify(); e != nil {
		return e
	}
	planned := map[string]assetsCandidate{}
	for _, c := range v.plan.state.candidates {
		planned[c.AssetID] = c
	}
	err := v.plan.state.snapshot.eachFact(ctx, "visual_assets", func(f assetsFact) error {
		if f.text("owner_user_id") != v.plan.state.owner {
			return nil
		}
		if e := verify(); e != nil {
			return e
		}
		input, _, _, e := v.plan.custodyInputMode(f, planned, maximum, v.modePolicy)
		if e != nil {
			return e
		}
		if e = visit(input); e != nil {
			return e
		}
		return verify()
	})
	if err != nil {
		return err
	}
	return verify()
}
