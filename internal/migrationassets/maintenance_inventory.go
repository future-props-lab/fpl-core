package migrationassets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

// MetadataRequest is explicit approved frozen metadata evidence. It is never a
// runtime source fallback or authorization for copying/starting any job.
type MetadataRequest = sourceimport.AssetsReadRequest

type Inventory struct {
	source       Source
	organization func(context.Context, func(OrganizationEvidence) error) error
	owner        string
	ids          map[string]bool
	check        func(context.Context) error
}

func (Inventory) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private verified source inventory]")
}
func (Inventory) MarshalJSON() ([]byte, error) { return nil, ErrUnverified }
func (i Inventory) Source() Source             { return i.source }
func (i Inventory) OwnerID() string            { return i.owner }
func (i Inventory) Check(ctx context.Context) error {
	if i.check == nil {
		return ErrUnverified
	}
	return i.check(ctx)
}

// AssertAbsent proves absence from this original owner's complete frozen asset
// rows, rather than treating a missing/new/partially copied custody as deletion.
func (i Inventory) AssertAbsent(ctx context.Context, id string) error {
	if err := i.Check(ctx); err != nil {
		return err
	}
	if !metadataUUID(id) || i.ids[id] {
		return ErrUnverified
	}
	return nil
}

// WithInventory verifies the actual approved Assets/Identity snapshots, then
// compares every owner asset row with committed custody. It reads no original
// source media bytes. Missing original rows may be retained as inactive history
// only while this complete inventory lease is valid.
func (s *Store) WithInventory(ctx context.Context, q MetadataRequest, owner string, fn func(Inventory) error) (resultErr error) {
	if s == nil || s.store == nil || fn == nil {
		return ErrUnverified
	}
	snapshot, err := sourceimport.ReadAssetsSnapshot(ctx, q)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, snapshot.Close()) }()
	plan, err := sourceimport.PlanAssetsImport(ctx, snapshot, sourceimport.AssetsPlanRequest{OwnerID: owner})
	if err != nil {
		return err
	}
	summary := plan.Summary()
	source := summary.Source
	if !summary.Valid || s.config.Source != (Source{source.Revision, source.ManifestSHA256, source.IdentitySHA256, source.AssetsSHA256}) {
		return ErrUnverified
	}
	ids := map[string]bool{}
	err = plan.VisitCustodyFacts(ctx, func(f sourceimport.AssetsCustodyFact) error {
		if f.Table != "visual_assets" {
			return nil
		}
		if !f.KnownTable || f.OwnerID != owner || f.Source != source || f.PlanSHA256 != summary.PlanSHA256 {
			return ErrUnverified
		}
		var row metadataRow
		if metadataDecode(f.TypedRow, 1<<20, &row) != nil || row.Table != f.Table || row.SHA256 != f.RowSHA256 {
			return ErrUnverified
		}
		id, e := row.Cells["id"].text()
		actualOwner, o := row.Cells["owner_user_id"].text()
		if e != nil || o != nil || actualOwner != owner || !metadataUUID(id) || ids[id] {
			return ErrUnverified
		}
		ids[id] = true
		return nil
	})
	if err != nil {
		return err
	}
	known, err := s.store.AliasIDs(ctx, owner)
	if err != nil || len(known) != len(ids) || len(ids) != summary.Assets {
		return ErrUnverified
	}
	for _, id := range known {
		if !ids[id] {
			return ErrUnverified
		}
		m, err := s.reader.Lookup(ctx, owner, id)
		if err != nil {
			return err
		}
		if err = m.WithPrivate(ctx, func(_ assets.Asset, _ []byte, p MetadataEvidence) error {
			if p.PlanSHA256 != summary.PlanSHA256 {
				return ErrUnverified
			}
			return s.checkSource(p.Source)
		}); err != nil {
			return err
		}
	}
	var active atomic.Bool
	active.Store(true)
	defer active.Store(false)
	inventory := Inventory{owner: owner, ids: ids, source: s.config.Source}
	inventory.check = func(ctx context.Context) error {
		if !active.Load() {
			return ErrUnverified
		}
		return plan.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error {
			if b.Source != source || b.OriginOwnerID != owner || b.PlanSHA256 != summary.PlanSHA256 {
				return ErrUnverified
			}
			return nil
		})
	}
	inventory.organization = organizationVisitor(plan, inventory)
	if err = inventory.Check(ctx); err != nil {
		return err
	}
	err = fn(inventory)
	return errors.Join(err, inventory.Check(ctx))
}
