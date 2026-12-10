package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourceassets"
	"github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type Reference struct {
	AssetID, Table, Field, ResourceID string
	Historical                        bool
}
type OriginalPlan struct {
	Version                                                      int
	Application, Instance, Owner, ManifestSHA256, BusinessSHA256 string
	AssetIDs                                                     []string
	Unavailable                                                  []Reference
	Organization                                                 []originals.OrganizationSnapshot
}
type AssemblyResult struct {
	State                                             string `json:"state"`
	Assets, Unavailable, Folders, ReferenceSets, Pins int
	PublicationSHA256                                 string `json:"publication_sha256"`
}

func originalItem(c Contract, e originals.Evidence) sourceassets.SourceOriginalImportItem {
	a, p := e.Asset(), e.Provenance()
	v := a
	v.StorageVersion = assets.ImportedStorageVersion
	v.StorageKey = "source-" + p.SourceFingerprint
	v.Kind = p.Kind
	v.MIMEType = p.MIME
	v.ProjectID, v.GalgameProjectID, v.MotionProjectID, v.FolderID = sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}
	if c.Service != "video" {
		v.VideoProjectID = sql.NullString{}
	}
	b := sourceassets.Binding{Schema: 1, Owner: a.OwnerID, AssetID: a.ID, Application: c.Application, Locator: v.StorageKey, Filename: a.OriginalFilename, Kind: p.Kind, MIME: p.MIME, SHA256: p.ContentSHA256, SourceFingerprint: p.SourceFingerprint, ByteSize: a.ByteSize}
	return sourceassets.SourceOriginalImportItem{SourceRow: e.SourceRow(), SourceAssetRowSHA256: p.SourceAssetRowSHA256, SourcePlanSHA256: p.PlanSHA256, Original: sourceassets.SnapshotSourceOriginal(a), Projection: sourceassets.SnapshotSourceOriginal(v), Binding: b}
}

// AssembleOriginals consumes only provider-verified reference slots. A missing
// current original fails; only the provider's explicit terminal-history rule
// plus Core's complete frozen inventory may classify a historical absence.
func AssembleOriginals(ctx context.Context, c Contract, root, owner string, refs []Reference, core *originals.Store, inventory originals.Inventory, allowMissing func(context.Context, *sql.DB, Reference) error) (out AssemblyResult, resultErr error) {
	phase := "original_binding"
	defer func() {
		if resultErr != nil {
			resultErr = &Failure{phase, resultErr}
		}
	}()
	if !valid(c) || core == nil || allowMissing == nil || inventory.OwnerID() != owner {
		return out, ErrUnconfirmed
	}
	err := apphost.WithPausedInstallation(ctx, root, c.Application, func(bound apphost.PausedInstallation) error {
		if bound.AccountID != owner {
			return ErrUnconfirmed
		}
		if e := inventory.Check(ctx); e != nil {
			return e
		}
		receipt, e := readBusiness(root)
		if e != nil || receipt.State != "business_staged" || receipt.Application != c.Application || receipt.Instance != bound.Instance || receipt.Owner != owner || receipt.ManifestSHA256 != inventory.Source().ManifestSHA256 {
			return ErrUnconfirmed
		}
		business, e := hashFile(ctx, filepath.Join(root, c.Service, "service.db"))
		if e != nil || business.SHA256 != receipt.TargetSHA256 {
			return ErrUnconfirmed
		}
		db, e := openDB(ctx, business.Path)
		if e != nil {
			return e
		}
		defer db.Close()
		phase = "original_metadata"
		available := map[string]assets.Asset{}
		need := map[string]bool{}
		for _, r := range refs {
			need[r.AssetID] = true
		}
		if e = core.VisitMetadata(ctx, owner, func(a assets.Asset) error {
			available[a.ID] = a
			if c.Service == "video" && a.VideoProjectID.Valid {
				need[a.ID] = true
			}
			return nil
		}); e != nil {
			return e
		}
		phase = "original_organization"
		all := []originals.OrganizationEvidence{}
		if e = inventory.VisitOrganization(ctx, func(v originals.OrganizationEvidence) error { all = append(all, v); return nil }); e != nil {
			return e
		}
		sets := map[string]bool{}
		folders := map[string]originals.OrganizationSnapshot{}
		selected := map[string]bool{}
		facts := []originals.OrganizationSnapshot{}
		evidence := map[string]originals.OrganizationEvidence{}
		for _, v := range all {
			d := v.Snapshot()
			evidence[d.Table+":"+d.RowSHA256] = v
			if f := d.Folder; f != nil {
				folders[f.ID] = d
			}
			if s := d.ReferenceSet; s != nil && s.ServiceID == c.Service {
				if s.OwnerID != owner {
					return ErrUnconfirmed
				}
				sets[s.ID] = true
				facts = append(facts, d)
			}
		}
		for _, v := range all {
			d := v.Snapshot()
			if p := d.ReferencePin; p != nil && sets[p.ReferenceSetID] {
				need[p.AssetID] = true
				facts = append(facts, d)
			}
		}
		plan := OriginalPlan{Version: 1, Application: c.Application, Instance: bound.Instance, Owner: owner, ManifestSHA256: receipt.ManifestSHA256, BusinessSHA256: receipt.TargetSHA256, AssetIDs: []string{}, Unavailable: []Reference{}, Organization: []originals.OrganizationSnapshot{}}
		absent := map[string]bool{}
		for id := range need {
			a, ok := available[id]
			if !ok {
				if e = inventory.AssertAbsent(ctx, id); e != nil {
					return e
				}
				absent[id] = true
				continue
			}
			if a.OwnerID != owner {
				return ErrUnconfirmed
			}
			plan.AssetIDs = append(plan.AssetIDs, id)
			if a.FolderID.Valid {
				d, ok := folders[a.FolderID.String]
				if !ok {
					return ErrUnconfirmed
				}
				if !d.Folder.ProjectID.Valid {
					selected[a.FolderID.String] = true
				}
			}
		}
		// Pins are live retention facts and cannot silently lose their original.
		for _, d := range facts {
			if d.ReferencePin != nil && absent[d.ReferencePin.AssetID] {
				return ErrUnconfirmed
			}
		}
		for _, r := range refs {
			if absent[r.AssetID] {
				phase = "missing_original_" + r.Table
				if !r.Historical || allowMissing(ctx, db, r) != nil {
					return ErrUnconfirmed
				}
				plan.Unavailable = append(plan.Unavailable, r)
			}
		}
		visiting, included := map[string]bool{}, map[string]bool{}
		var include func(string) error
		include = func(id string) error {
			if included[id] {
				return nil
			}
			if visiting[id] {
				return ErrUnconfirmed
			}
			d, ok := folders[id]
			if !ok || d.Folder.OwnerID != owner || d.Folder.ProjectID.Valid {
				return ErrUnconfirmed
			}
			visiting[id] = true
			if d.Folder.ParentID.Valid {
				if e := include(d.Folder.ParentID.String); e != nil {
					return e
				}
			}
			visiting[id] = false
			included[id] = true
			facts = append(facts, d)
			return nil
		}
		for id := range selected {
			if e = include(id); e != nil {
				return e
			}
		}
		sort.Strings(plan.AssetIDs)
		sort.Slice(plan.Unavailable, func(i, j int) bool {
			a, _ := json.Marshal(plan.Unavailable[i])
			b, _ := json.Marshal(plan.Unavailable[j])
			return string(a) < string(b)
		})
		sort.Slice(facts, func(i, j int) bool {
			a, b := facts[i], facts[j]
			if a.Table != b.Table {
				return a.Table < b.Table
			}
			return a.RowSHA256 < b.RowSHA256
		})
		plan.Organization = facts
		raw, e := json.Marshal(plan)
		if e != nil {
			return e
		}
		planSHA := hash(raw)
		path := filepath.Join(root, "source-originals-plan.json")
		if old, e := privatefile.Read(path, 64<<20); e == nil {
			var prior OriginalPlan
			if decode(old, &prior) != nil || !same(prior, plan) {
				return ErrUnconfirmed
			}
		} else if os.IsNotExist(e) {
			if e = privatefile.JSON(path, plan); e != nil {
				return e
			}
		} else {
			return e
		}
		check := func(ctx context.Context) error {
			if e := bound.Check(ctx); e != nil {
				return e
			}
			return inventory.Check(ctx)
		}
		origin := sourceassets.SourceOriginalImportOrigin{ManifestSHA256: receipt.ManifestSHA256, ProviderReceiptSHA256: planSHA, TargetInstance: bound.Instance}
		files, e := openDB(ctx, filepath.Join(root, "assets/service.db"))
		if e != nil {
			return e
		}
		defer files.Close()
		bindings := sourceassets.SourceOriginalBindings{DB: files, Application: c.Application, Service: c.Service}
		for _, id := range plan.AssetIDs {
			phase = "validate_original"
			if e = core.WithOriginal(ctx, owner, id, func(ev originals.Evidence) error {
				phase = "import_original"
				item := originalItem(c, ev)
				_, e := bindings.ImportSourceOriginals(ctx, sourceassets.SourceOriginalImport{Origin: origin, Items: []sourceassets.SourceOriginalImportItem{item}}, sourceassets.SourceOriginalImportChecks{CheckStaging: func(ctx context.Context, o sourceassets.SourceOriginalImportOrigin) error {
					if o != origin {
						return ErrUnconfirmed
					}
					return check(ctx)
				}, VerifySource: func(ctx context.Context, o sourceassets.SourceOriginalImportOrigin, got sourceassets.SourceOriginalImportItem) error {
					if o != origin || !reflect.DeepEqual(got, item) {
						return ErrUnconfirmed
					}
					return ev.Check(ctx)
				}})
				if e != nil {
					return e
				}
				phase = "project_original"
				return core.Project(ctx, owner, c.Application, id, planSHA, func(ctx context.Context, p originals.Projection) error {
					if e := check(ctx); e != nil {
						return e
					}
					return bindings.VerifyImportedOriginal(ctx, origin, p)
				})
			}); e != nil {
				return e
			}
		}
		selectedEvidence := []originals.OrganizationEvidence{}
		for _, d := range facts {
			selectedEvidence = append(selectedEvidence, evidence[d.Table+":"+d.RowSHA256])
		}
		phase = "import_organization"
		org, e := bindings.ImportSourceOrganization(ctx, owner, selectedEvidence, plan.AssetIDs, sourceassets.SourceOrganizationChecks{CheckStaging: check, VerifyScope: func(ctx context.Context, d originals.OrganizationSnapshot) error {
			ev, ok := evidence[d.Table+":"+d.RowSHA256]
			if !ok || !same(ev.Snapshot(), d) {
				return ErrUnconfirmed
			}
			return ev.Check(ctx)
		}})
		if e != nil {
			return e
		}
		if e = bindings.VerifySourceOrganization(ctx, owner, facts, plan.AssetIDs); e != nil {
			return e
		}
		for _, directory := range []string{"source-original-cache"} {
			p := filepath.Join(root, directory)
			if _, e = os.Lstat(p); os.IsNotExist(e) {
				if e = os.Mkdir(p, 0700); e != nil {
					return e
				}
			} else if _, e = privatefile.CheckRoot(p); e != nil {
				return e
			}
		}
		phase = "verify_original_publication"
		p := publication.Provider{Version: 1, State: "verified_stopped", Application: c.Application, Instance: bound.Instance, AccountID: owner, CoreOrigin: bound.CoreOrigin, ApplicationOrigin: bound.ApplicationOrigin, Source: inventory.Source(), BusinessSHA256: receipt.TargetSHA256, OrganizationPlanSHA256: planSHA, BaseOriginalPlanSHA256: planSHA, UnavailableHistoricalAssets: len(absent), Organization: map[string]int{"folders": org.Folders, "reference_sets": org.ReferenceSets, "reference_pins": org.Pins, "folder_placements": org.Placements}, Sidefiles: receipt.History, Originals: []originals.Projection{}}
		for _, id := range plan.AssetIDs {
			v, e := bindings.SourceOriginalPublication(ctx, owner, id)
			if e != nil {
				return e
			}
			if e = core.VerifyProjection(ctx, v); e != nil {
				return e
			}
			p.Originals = append(p.Originals, v)
		}
		if e = check(ctx); e != nil {
			return e
		}
		encoded, e := json.Marshal(p)
		if e != nil {
			return e
		}
		encoded = append(encoded, '\n')
		dest := filepath.Join(root, "application-source-publication.json")
		if old, e := privatefile.Read(dest, 64<<20); e == nil {
			if string(old) != string(encoded) {
				return ErrUnconfirmed
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		if e = privatefile.Write(dest, encoded); e != nil {
			return e
		}
		out = AssemblyResult{State: "verified_stopped", Assets: len(plan.AssetIDs), Unavailable: len(absent), Folders: org.Folders, ReferenceSets: org.ReferenceSets, Pins: org.Pins, PublicationSHA256: hash(encoded)}
		return check(ctx)
	})
	return out, err
}
