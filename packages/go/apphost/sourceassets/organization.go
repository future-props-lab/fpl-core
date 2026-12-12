// Adapted from Visual's verified original-import implementation; Core owns this shared component.
package sourceassets

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"

	coreoriginals "github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type SourceOrganizationChecks struct {
	CheckStaging func(context.Context) error
	VerifyScope  func(context.Context, coreoriginals.OrganizationSnapshot) error
}
type SourceOrganizationResult struct{ Folders, Links, ReferenceSets, Pins, Placements int }

func sourceNull(v sql.NullString) any {
	if v.Valid {
		return v.String
	}
	return nil
}
func organizationValues(d coreoriginals.OrganizationSnapshot) (string, []string, []any, error) {
	if v := d.Folder; v != nil && d.Table == "visual_asset_folders" {
		return d.Table, []string{"id", "owner_user_id", "project_id", "parent_id", "name", "revision", "created_at", "updated_at"}, []any{v.ID, v.OwnerID, sourceNull(v.ProjectID), sourceNull(v.ParentID), v.Name, v.Revision, v.CreatedAt, v.UpdatedAt}, nil
	}
	if v := d.VisualLink; v != nil && d.Table == "asset_visual_project_links" {
		return d.Table, []string{"id", "owner_user_id", "project_id", "asset_id", "folder_id", "display_name", "revision", "created_at", "updated_at"}, []any{v.ID, v.OwnerID, v.ProjectID, v.AssetID, sourceNull(v.FolderID), v.DisplayName, v.Revision, v.CreatedAt, v.UpdatedAt}, nil
	}
	if v := d.ReferenceSet; v != nil && d.Table == "asset_reference_sets" {
		deleted := int64(0)
		if v.Deleted {
			deleted = 1
		}
		return d.Table, []string{"id", "owner_user_id", "service_id", "resource_kind", "resource_id", "resource_revision", "revision", "updated_at", "deleted", "scope_project_id"}, []any{v.ID, v.OwnerID, v.ServiceID, v.ResourceKind, v.ResourceID, v.ResourceRevision, v.Revision, v.UpdatedAt, deleted, sourceNull(v.ScopeProjectID)}, nil
	}
	if v := d.ReferencePin; v != nil && d.Table == "asset_reference_pins" {
		return d.Table, []string{"reference_set_id", "asset_id", "owner_user_id"}, []any{v.ReferenceSetID, v.AssetID, v.OwnerID}, nil
	}
	return "", nil, nil, sourceOriginalConflict()
}
func insertOrganizationFact(ctx context.Context, tx *sql.Tx, d coreoriginals.OrganizationSnapshot) error {
	table, columns, values, err := organizationValues(d)
	if err != nil {
		return err
	}
	markers := strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",")
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO "+table+"("+strings.Join(columns, ",")+") VALUES("+markers+")", values...); err != nil {
		return err
	}
	return verifyOrganizationFact(ctx, tx, d)
}

// Counts prove completeness only after every requested row has a distinct
// physical key and belongs to the selected account and service. Pins use a
// composite key, so two different assets in the same set remain valid.
type organizationKey struct{ table, id, assetID string }
type organizationKeys map[organizationKey]bool

func (seen organizationKeys) add(owner, service string, d coreoriginals.OrganizationSnapshot) bool {
	key := organizationKey{table: d.Table}
	var actualOwner string
	switch {
	case d.Folder != nil && d.Table == "visual_asset_folders":
		actualOwner, key.id = d.Folder.OwnerID, d.Folder.ID
	case d.VisualLink != nil && d.Table == "asset_visual_project_links" && service == "visual":
		actualOwner, key.id = d.VisualLink.OwnerID, d.VisualLink.ID
	case d.ReferenceSet != nil && d.Table == "asset_reference_sets" && service != "" && d.ReferenceSet.ServiceID == service:
		actualOwner, key.id = d.ReferenceSet.OwnerID, d.ReferenceSet.ID
	case d.ReferencePin != nil && d.Table == "asset_reference_pins":
		actualOwner, key.id, key.assetID = d.ReferencePin.OwnerID, d.ReferencePin.ReferenceSetID, d.ReferencePin.AssetID
	default:
		return false
	}
	if actualOwner != owner || key.id == "" || seen[key] {
		return false
	}
	seen[key] = true
	return true
}

// Every edge must resolve in this selection. Database foreign keys alone
// can point to another account's rows. Order parents before children without
// recursing through an untrusted folder hierarchy.
type organizationPlan struct {
	order   []int
	folders map[string]*coreoriginals.FolderSnapshot
}

func planOrganization(owner, service string, facts []coreoriginals.OrganizationSnapshot, ids []string) (*organizationPlan, error) {
	seen := organizationKeys{}
	for _, id := range ids {
		key := organizationKey{table: "visual_assets", id: id}
		if id == "" || seen[key] {
			return nil, sourceOriginalConflict()
		}
		seen[key] = true
	}
	plan := &organizationPlan{order: make([]int, 0, len(facts)), folders: map[string]*coreoriginals.FolderSnapshot{}}
	children := map[string][]int{}
	groups := map[string][]int{}
	for i, d := range facts {
		if !seen.add(owner, service, d) {
			return nil, sourceOriginalConflict()
		}
		if d.Table != "visual_asset_folders" {
			groups[d.Table] = append(groups[d.Table], i)
			continue
		}
		f := d.Folder
		plan.folders[f.ID] = f
		if f.ParentID.Valid {
			children[f.ParentID.String] = append(children[f.ParentID.String], i)
		} else {
			plan.order = append(plan.order, i)
		}
	}
	for i := 0; i < len(plan.order); i++ {
		parent := facts[plan.order[i]].Folder
		for _, child := range children[parent.ID] {
			if facts[child].Folder.ProjectID != parent.ProjectID {
				return nil, sourceOriginalConflict()
			}
			plan.order = append(plan.order, child)
		}
	}
	// Missing parents and cycles both leave unreachable folders.
	if len(plan.order) != len(plan.folders) {
		return nil, sourceOriginalConflict()
	}
	for _, i := range groups["asset_visual_project_links"] {
		link := facts[i].VisualLink
		if link.ProjectID == "" || !seen[organizationKey{table: "visual_assets", id: link.AssetID}] {
			return nil, sourceOriginalConflict()
		}
		if link.FolderID.Valid {
			folder := plan.folders[link.FolderID.String]
			if folder == nil || !folder.ProjectID.Valid || folder.ProjectID.String != link.ProjectID {
				return nil, sourceOriginalConflict()
			}
		}
	}
	for _, i := range groups["asset_reference_pins"] {
		pin := facts[i].ReferencePin
		if !seen[organizationKey{table: "asset_reference_sets", id: pin.ReferenceSetID}] || !seen[organizationKey{table: "visual_assets", id: pin.AssetID}] {
			return nil, sourceOriginalConflict()
		}
	}
	for _, table := range []string{"asset_reference_sets", "asset_visual_project_links", "asset_reference_pins"} {
		plan.order = append(plan.order, groups[table]...)
	}
	return plan, nil
}

// A provider may deliberately omit an original's historical folder. In that
// case leave the staged projection untouched.
func (p *organizationPlan) placement(receipt *sourceOriginalReceipt) (sql.NullString, error) {
	if receipt == nil {
		return sql.NullString{}, sourceOriginalConflict()
	}
	id := receipt.Item.Original.FolderID
	f := p.folders[id.String]
	if !id.Valid || f == nil {
		return sql.NullString{}, nil
	}
	if f.ProjectID.Valid && f.ProjectID != receipt.Item.Projection.ProjectID {
		return sql.NullString{}, sourceOriginalConflict()
	}
	return id, nil
}

func verifyOrganizationFact(ctx context.Context, q query, d coreoriginals.OrganizationSnapshot) error {
	table, columns, values, err := organizationValues(d)
	if err != nil {
		return err
	}
	selectors := append([]string(nil), columns...)
	for i, col := range selectors {
		if col == "created_at" || col == "updated_at" {
			selectors[i] = "CAST(" + col + " AS TEXT)"
		}
	}
	where, args := "id=?", []any{values[0]}
	if table == "asset_reference_pins" {
		where = "reference_set_id=? AND asset_id=?"
		args = values[:2]
	}
	actual := make([]any, len(values))
	into := make([]any, len(values))
	for i := range actual {
		into[i] = &actual[i]
	}
	if err = q.QueryRowContext(ctx, "SELECT "+strings.Join(selectors, ",")+" FROM "+table+" WHERE "+where, args...).Scan(into...); err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, values) {
		return sourceOriginalConflict()
	}
	return nil
}

// ImportSourceOrganization retains original IDs/revisions with trusted Core
// inventory evidence and application-owned scope checks. It creates no jobs or pins
// for another service. A surrounding durable provider intent must precede this
// transaction; an interrupted retry verifies every existing row exactly.
func (s SourceOriginalBindings) ImportSourceOrganization(ctx context.Context, owner string, facts []coreoriginals.OrganizationEvidence, assetIDs []string, checks SourceOrganizationChecks) (result SourceOrganizationResult, resultErr error) {
	if !s.ready() || owner == "" || checks.CheckStaging == nil || checks.VerifyScope == nil || len(facts) > 100_000 || len(assetIDs) > 100_000 {
		return result, sourceOriginalConflict()
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return result, err
	}
	if err := checks.CheckStaging(ctx); err != nil {
		return result, err
	}
	rows := make([]coreoriginals.OrganizationSnapshot, 0, len(facts))
	for _, e := range facts {
		if err := e.Check(ctx); err != nil {
			return result, err
		}
		d := e.Snapshot()
		if err := checks.VerifyScope(ctx, d); err != nil {
			return result, err
		}
		rows = append(rows, d)
	}
	plan, err := planOrganization(owner, s.Service, rows, assetIDs)
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		for _, i := range plan.order {
			d := rows[i]
			if err := insertOrganizationFact(ctx, tx, d); err != nil {
				return err
			}
			switch d.Table {
			case "visual_asset_folders":
				result.Folders++
			case "asset_visual_project_links":
				result.Links++
			case "asset_reference_sets":
				result.ReferenceSets++
			case "asset_reference_pins":
				result.Pins++
			}
		}
		for _, id := range assetIDs {
			receipt, err := s.loadSourceOriginal(ctx, tx, owner, id)
			if err != nil {
				return err
			}
			folder, err := plan.placement(receipt)
			if err != nil {
				return err
			}
			if !folder.Valid {
				continue
			}
			var current sql.NullString
			if err = tx.QueryRowContext(ctx, `SELECT folder_id FROM visual_assets WHERE owner_user_id=? AND id=?`, owner, id).Scan(&current); err != nil {
				return err
			}
			if current.Valid && current != folder {
				return sourceOriginalConflict()
			}
			if err = sourceOriginalWriteOne(ctx, tx, `UPDATE visual_assets SET folder_id=? WHERE owner_user_id=? AND id=?`, folder.String, owner, id); err != nil {
				return err
			}
			result.Placements++
		}
		// Check source leases and root intent again before committing. These checks
		// perform no calls into this transaction's database.
		for _, e := range facts {
			if err := e.Check(ctx); err != nil {
				return err
			}
		}
		return checks.CheckStaging(ctx)
	})
	if err != nil {
		return SourceOrganizationResult{}, fmt.Errorf("source organization not confirmed: %w", err)
	}
	if err = checks.CheckStaging(ctx); err != nil {
		return result, err
	}
	return result, nil
}

// VerifySourceOrganization is a read-only first-publication check. Once the
// application is published these organization rows remain normally editable;
// this exact-source comparison is deliberately an offline import check.
func (s SourceOriginalBindings) VerifySourceOrganization(ctx context.Context, owner string, facts []coreoriginals.OrganizationSnapshot, assetIDs []string) error {
	if !s.ready() || owner == "" {
		return sourceOriginalConflict()
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return err
	}
	plan, err := planOrganization(owner, s.Service, facts, assetIDs)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, d := range facts {
		if err := verifyOrganizationFact(ctx, s.DB, d); err != nil {
			return err
		}
		counts[d.Table]++
	}
	for _, table := range []string{"visual_asset_folders", "asset_visual_project_links", "asset_reference_sets", "asset_reference_pins"} {
		var count int
		if s.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE owner_user_id=?", owner).Scan(&count) != nil || count != counts[table] {
			return sourceOriginalConflict()
		}
	}
	for _, id := range assetIDs {
		receipt, err := s.loadSourceOriginal(ctx, s.DB, owner, id)
		if err != nil {
			return err
		}
		expected, err := plan.placement(receipt)
		if err != nil {
			return err
		}
		if !expected.Valid {
			expected = receipt.Item.Projection.FolderID
		}
		var actual sql.NullString
		if s.DB.QueryRowContext(ctx, `SELECT folder_id FROM visual_assets WHERE owner_user_id=? AND id=?`, owner, id).Scan(&actual) != nil || actual != expected {
			return sourceOriginalConflict()
		}
	}
	var count int
	if s.DB.QueryRowContext(ctx, `SELECT count(*) FROM visual_assets WHERE owner_user_id=?`, owner).Scan(&count) != nil || count != len(assetIDs) {
		return sourceOriginalConflict()
	}
	return nil
}
