package migrationassets

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

type FolderSnapshot struct {
	ID, OwnerID, Name, CreatedAt, UpdatedAt string
	ProjectID, ParentID                     sql.NullString
	Revision                                int64
}
type VisualLinkSnapshot struct {
	ID, OwnerID, ProjectID, AssetID, DisplayName, CreatedAt, UpdatedAt string
	FolderID                                                           sql.NullString
	Revision                                                           int64
}
type ReferenceSetSnapshot struct {
	ID, OwnerID, ServiceID, ResourceKind, ResourceID, UpdatedAt string
	ScopeProjectID                                              sql.NullString
	ResourceRevision, Revision                                  int64
	Deleted                                                     bool
}
type ReferencePinSnapshot struct{ ReferenceSetID, AssetID, OwnerID string }
type OrganizationSnapshot struct {
	Table, RowSHA256, PlanSHA256, ManifestSHA256 string
	Folder                                       *FolderSnapshot
	VisualLink                                   *VisualLinkSnapshot
	ReferenceSet                                 *ReferenceSetSnapshot
	ReferencePin                                 *ReferencePinSnapshot
	SourceRow                                    []byte
}

// OrganizationEvidence is borrowed until the enclosing WithInventory returns.
// DTO copies never replace Check, which remains bound to the actual complete
// frozen source and cannot be created or rehydrated from JSON by a provider.
type OrganizationEvidence struct {
	data  OrganizationSnapshot
	check func(context.Context) error
}

func (OrganizationEvidence) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private verified organization fact]")
}
func (OrganizationEvidence) MarshalJSON() ([]byte, error) { return nil, ErrUnverified }
func (e OrganizationEvidence) Check(ctx context.Context) error {
	if e.check == nil {
		return ErrUnverified
	}
	return e.check(ctx)
}
func (e OrganizationEvidence) Snapshot() OrganizationSnapshot {
	d := e.data
	d.SourceRow = slices.Clone(d.SourceRow)
	if d.Folder != nil {
		v := *d.Folder
		d.Folder = &v
	}
	if d.VisualLink != nil {
		v := *d.VisualLink
		d.VisualLink = &v
	}
	if d.ReferenceSet != nil {
		v := *d.ReferenceSet
		d.ReferenceSet = &v
	}
	if d.ReferencePin != nil {
		v := *d.ReferencePin
		d.ReferencePin = &v
	}
	return d
}
func (i Inventory) VisitOrganization(ctx context.Context, fn func(OrganizationEvidence) error) error {
	if fn == nil || i.organization == nil {
		return ErrUnverified
	}
	if err := i.Check(ctx); err != nil {
		return err
	}
	return i.organization(ctx, fn)
}
func organizationFact(f sourceimport.AssetsCustodyFact) (OrganizationSnapshot, error) {
	d := OrganizationSnapshot{Table: f.Table, RowSHA256: f.RowSHA256, PlanSHA256: f.PlanSHA256, ManifestSHA256: f.Source.ManifestSHA256, SourceRow: slices.Clone(f.TypedRow)}
	if !f.KnownTable {
		return d, ErrUnverified
	}
	var r metadataRow
	if metadataDecode(f.TypedRow, 1<<20, &r) != nil || r.Table != f.Table || r.SHA256 != f.RowSHA256 || r.RowID == nil {
		return d, ErrUnverified
	}
	canonical, err := json.Marshal(struct {
		RowID *int64
		Cells map[string]metadataCell
	}{r.RowID, r.Cells})
	if err != nil || digest(canonical) != r.SHA256 {
		return d, ErrUnverified
	}
	var stringsInto map[string]*string
	var integersInto map[string]*int64
	var nullsInto map[string]*sql.NullString
	expected := 0
	switch f.Table {
	case "visual_asset_folders":
		v := &FolderSnapshot{}
		d.Folder = v
		expected = 8
		stringsInto = map[string]*string{"id": &v.ID, "owner_user_id": &v.OwnerID, "name": &v.Name, "created_at": &v.CreatedAt, "updated_at": &v.UpdatedAt}
		integersInto = map[string]*int64{"revision": &v.Revision}
		nullsInto = map[string]*sql.NullString{"project_id": &v.ProjectID, "parent_id": &v.ParentID}
	case "asset_visual_project_links":
		v := &VisualLinkSnapshot{}
		d.VisualLink = v
		expected = 9
		stringsInto = map[string]*string{"id": &v.ID, "owner_user_id": &v.OwnerID, "project_id": &v.ProjectID, "asset_id": &v.AssetID, "display_name": &v.DisplayName, "created_at": &v.CreatedAt, "updated_at": &v.UpdatedAt}
		integersInto = map[string]*int64{"revision": &v.Revision}
		nullsInto = map[string]*sql.NullString{"folder_id": &v.FolderID}
	case "asset_reference_sets":
		v := &ReferenceSetSnapshot{}
		d.ReferenceSet = v
		expected = 10
		stringsInto = map[string]*string{"id": &v.ID, "owner_user_id": &v.OwnerID, "service_id": &v.ServiceID, "resource_kind": &v.ResourceKind, "resource_id": &v.ResourceID, "updated_at": &v.UpdatedAt}
		integersInto = map[string]*int64{"resource_revision": &v.ResourceRevision, "revision": &v.Revision}
		nullsInto = map[string]*sql.NullString{"scope_project_id": &v.ScopeProjectID}
		deleted, e := r.Cells["deleted"].integer()
		if e != nil || (deleted != 0 && deleted != 1) {
			return d, ErrUnverified
		}
		v.Deleted = deleted == 1
	case "asset_reference_pins":
		v := &ReferencePinSnapshot{}
		d.ReferencePin = v
		expected = 3
		stringsInto = map[string]*string{"reference_set_id": &v.ReferenceSetID, "asset_id": &v.AssetID, "owner_user_id": &v.OwnerID}
	default:
		return d, ErrUnverified
	}
	if len(r.Cells) != expected {
		return d, ErrUnverified
	}
	for name, dest := range stringsInto {
		v, e := r.Cells[name].text()
		if e != nil {
			return d, ErrUnverified
		}
		*dest = v
	}
	for name, dest := range integersInto {
		v, e := r.Cells[name].integer()
		if e != nil || v < 0 {
			return d, ErrUnverified
		}
		*dest = v
	}
	for name, dest := range nullsInto {
		v, e := r.Cells[name].nullable()
		if e != nil {
			return d, ErrUnverified
		}
		*dest = v
	}
	owner, e := r.Cells["owner_user_id"].text()
	if e != nil || owner != f.OwnerID {
		return d, ErrUnverified
	}
	return d, nil
}
func organizationVisitor(plan sourceimport.AssetsPlan, i Inventory) func(context.Context, func(OrganizationEvidence) error) error {
	return func(ctx context.Context, fn func(OrganizationEvidence) error) error {
		err := plan.VisitCustodyFacts(ctx, func(f sourceimport.AssetsCustodyFact) error {
			switch f.Table {
			case "visual_asset_folders", "asset_visual_project_links", "asset_reference_sets", "asset_reference_pins":
			default:
				return nil
			}
			if f.OwnerID != i.owner {
				return ErrUnverified
			}
			data, err := organizationFact(f)
			if err != nil {
				return err
			}
			evidence := OrganizationEvidence{data: data, check: i.Check}
			if err = evidence.Check(ctx); err != nil {
				return err
			}
			if err = fn(evidence); err != nil {
				return err
			}
			return evidence.Check(ctx)
		})
		if err != nil {
			return err
		}
		return i.Check(ctx)
	}
}
