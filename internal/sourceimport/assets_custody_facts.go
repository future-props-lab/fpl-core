package sourceimport

import (
	"context"
	"encoding/json"
	"slices"
)

// VisitCustodyFacts streams complete SQLite typed rows. It reads no originals
// and grants no permission. Unknown tables with a valid exact owner are archived
// as opaque facts; unclassified rows still require the global archive gate.
// visit must not call Snapshot.Close synchronously while holding this read.
func (p AssetsPlan) VisitCustodyFacts(ctx context.Context, visit func(AssetsCustodyFact) error) error {
	if p.state == nil || p.state.snapshot == nil || visit == nil {
		return assetsInvalid()
	}
	d := p.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.verify() != nil {
		return assetsInvalid()
	}
	names := make([]string, 0, len(p.state.snapshot.tables))
	for name := range p.state.snapshot.tables {
		if name != "_fpl_service_schema" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		known := p.state.snapshot.tables[name].Known
		err := p.state.snapshot.eachFact(ctx, name, func(f assetsFact) error {
			if f.text("owner_user_id") != p.state.owner {
				return nil
			}
			if d.verify() != nil {
				return assetsInvalid()
			}
			raw, err := json.Marshal(f)
			if err != nil {
				return assetsInvalid()
			}
			if err = visit(AssetsCustodyFact{Source: p.state.source, PlanSHA256: p.state.summary.PlanSHA256, OwnerID: p.state.owner, Table: name, RowSHA256: f.SHA256, KnownTable: known, TypedRow: raw}); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.verify() != nil {
				return assetsInvalid()
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.verify() != nil {
		return assetsInvalid()
	}
	return nil
}
