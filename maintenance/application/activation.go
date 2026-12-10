package application

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"path/filepath"
)

// Activate requires the same stopped provider baseline, immutable local original
// receipts and independent fresh Core proof before retaining the pause marker.
func Activate(ctx context.Context, c Contract, root, expected string) error {
	if !valid(c) {
		return ErrUnconfirmed
	}
	return apphost.ActivateSourceApplication(ctx, root, c.Application, expected, func(ctx context.Context, b apphost.PausedInstallation) error {
		raw, e := privatefile.Read(filepath.Join(root, "application-source-publication.json"), 64<<20)
		var p publication.Provider
		if e != nil || hash(raw) != expected || decode(raw, &p) != nil || p.Version != 1 || p.State != "verified_stopped" || p.Application != c.Application || p.Instance != b.Instance || p.AccountID != b.AccountID || p.CoreOrigin != b.CoreOrigin || p.ApplicationOrigin != b.ApplicationOrigin {
			return ErrUnconfirmed
		}
		receipt, e := readBusiness(root)
		if e != nil || receipt.State != "business_staged" || receipt.TargetSHA256 != p.BusinessSHA256 || receipt.ManifestSHA256 != p.Source.ManifestSHA256 {
			return ErrUnconfirmed
		}
		actual, e := hashFile(ctx, filepath.Join(root, c.Service, "service.db"))
		if e != nil || actual.SHA256 != receipt.TargetSHA256 || actual.Bytes != receipt.TargetBytes {
			return ErrUnconfirmed
		}
		if tree, e := sourcebusiness.VerifyTree(ctx, filepath.Join(root, "source-history"), p.Sidefiles.PlanSHA256); e != nil || tree != p.Sidefiles {
			return ErrUnconfirmed
		}
		raw, e = privatefile.Read(filepath.Join(root, "source-originals-plan.json"), 64<<20)
		var plan OriginalPlan
		if e != nil || decode(raw, &plan) != nil {
			return ErrUnconfirmed
		}
		canonical, _ := json.Marshal(plan)
		if hash(canonical) != p.OrganizationPlanSHA256 || plan.Application != c.Application || plan.Instance != b.Instance || plan.Owner != b.AccountID || len(plan.AssetIDs) != len(p.Originals) {
			return ErrUnconfirmed
		}
		db, e := openDB(ctx, filepath.Join(root, "assets/service.db"))
		if e != nil {
			return e
		}
		defer db.Close()
		bindings := sourceassets.SourceOriginalBindings{DB: db, Application: c.Application, Service: c.Service}
		if e = bindings.VerifySourceOrganization(ctx, b.AccountID, plan.Organization, plan.AssetIDs); e != nil {
			return e
		}
		for _, want := range p.Originals {
			actual, e := bindings.SourceOriginalPublication(ctx, b.AccountID, want.AssetID)
			if e != nil || actual != want {
				return ErrUnconfirmed
			}
		}
		return b.Check(ctx)
	})
}
