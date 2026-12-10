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

type organizationQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func verifyOrganizationFact(ctx context.Context, q organizationQuery, d coreoriginals.OrganizationSnapshot) error {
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
// inventory evidence and Visual-owned scope checks. It creates no jobs or pins
// for another service. A surrounding durable provider intent must precede this
// transaction; an interrupted retry verifies every existing row exactly.
func (s SourceOriginalBindings) ImportSourceOrganization(ctx context.Context, owner string, facts []coreoriginals.OrganizationEvidence, assetIDs []string, checks SourceOrganizationChecks) (result SourceOrganizationResult, resultErr error) {
	if s.DB == nil || !validApplication(s.Application) || owner == "" || checks.CheckStaging == nil || checks.VerifyScope == nil || len(facts) > 100_000 || len(assetIDs) > 100_000 {
		return result, sourceOriginalConflict()
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return result, err
	}
	if err := checks.CheckStaging(ctx); err != nil {
		return result, err
	}
	groups := map[string][]coreoriginals.OrganizationSnapshot{}
	folders := map[string]coreoriginals.OrganizationSnapshot{}
	for _, e := range facts {
		if err := e.Check(ctx); err != nil {
			return result, err
		}
		d := e.Snapshot()
		if err := checks.VerifyScope(ctx, d); err != nil {
			return result, err
		}
		if _, _, _, err := organizationValues(d); err != nil {
			return result, err
		}
		actualOwner := ""
		switch {
		case d.Folder != nil:
			actualOwner = d.Folder.OwnerID
		case d.VisualLink != nil:
			actualOwner = d.VisualLink.OwnerID
		case d.ReferenceSet != nil:
			actualOwner = d.ReferenceSet.OwnerID
			if d.ReferenceSet.ServiceID != s.Service {
				return result, sourceOriginalConflict()
			}
		case d.ReferencePin != nil:
			actualOwner = d.ReferencePin.OwnerID
		}
		if actualOwner != owner {
			return result, sourceOriginalConflict()
		}
		if d.Folder != nil {
			if _, ok := folders[d.Folder.ID]; ok {
				return result, sourceOriginalConflict()
			}
			folders[d.Folder.ID] = d
		} else {
			groups[d.Table] = append(groups[d.Table], d)
		}
	}
	ordered := []coreoriginals.OrganizationSnapshot{}
	visited := map[string]bool{}
	visiting := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if visited[id] {
			return nil
		}
		if visiting[id] {
			return sourceOriginalConflict()
		}
		d, ok := folders[id]
		if !ok {
			return sourceOriginalConflict()
		}
		visiting[id] = true
		if d.Folder.ParentID.Valid {
			if err := visit(d.Folder.ParentID.String); err != nil {
				return err
			}
		}
		visiting[id] = false
		visited[id] = true
		ordered = append(ordered, d)
		return nil
	}
	for id := range folders {
		if err := visit(id); err != nil {
			return result, err
		}
	}
	for _, table := range []string{"asset_reference_sets", "asset_visual_project_links", "asset_reference_pins"} {
		ordered = append(ordered, groups[table]...)
	}
	err := sqlite.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		for _, d := range ordered {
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
			receipt, err := loadSourceOriginal(ctx, tx, owner, id)
			if err != nil {
				return err
			}
			if receipt == nil {
				return sourceOriginalConflict()
			}
			original := receipt.Item.Original
			folder := original.FolderID
			if !folder.Valid {
				continue
			}
			d, ok := folders[folder.String]
			if !ok {
				continue
			}
			projection := receipt.Item.Projection
			if d.Folder.OwnerID != owner || d.Folder.ProjectID.Valid && (!projection.ProjectID.Valid || d.Folder.ProjectID.String != projection.ProjectID.String) {
				return sourceOriginalConflict()
			}
			var current sql.NullString
			if err = tx.QueryRowContext(ctx, `SELECT folder_id FROM visual_assets WHERE owner_user_id=? AND id=?`, owner, id).Scan(&current); err != nil {
				return err
			}
			if current.Valid && current != folder {
				return sourceOriginalConflict()
			}
			if _, err = tx.ExecContext(ctx, `UPDATE visual_assets SET folder_id=? WHERE owner_user_id=? AND id=?`, folder.String, owner, id); err != nil {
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
	if s.DB == nil || !validApplication(s.Application) || owner == "" {
		return sourceOriginalConflict()
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return err
	}
	counts := map[string]int{}
	folders := map[string]bool{}
	for _, d := range facts {
		if err := verifyOrganizationFact(ctx, s.DB, d); err != nil {
			return err
		}
		counts[d.Table]++
		if d.Folder != nil {
			folders[d.Folder.ID] = true
		}
	}
	for _, table := range []string{"visual_asset_folders", "asset_visual_project_links", "asset_reference_sets", "asset_reference_pins"} {
		var count int
		if s.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE owner_user_id=?", owner).Scan(&count) != nil || count != counts[table] {
			return sourceOriginalConflict()
		}
	}
	for _, id := range assetIDs {
		receipt, err := loadSourceOriginal(ctx, s.DB, owner, id)
		if err != nil {
			return err
		}
		if receipt == nil {
			return sourceOriginalConflict()
		}
		expected := receipt.Item.Projection.FolderID
		if original := receipt.Item.Original.FolderID; original.Valid && folders[original.String] {
			expected = original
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
