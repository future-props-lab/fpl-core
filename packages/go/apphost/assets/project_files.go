package assets

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ProjectScope selects a column of this component's own schema. The provider
// supplies the owned database/root and checks its business project separately.
type ProjectScope uint8

const (
	VisualProject ProjectScope = iota + 1
	VideoProject
	GalgameProject
	MotionProject
)

func (s *Store) ProjectFiles(ctx context.Context, owner, project string, scope ProjectScope) ([]Asset, error) {
	column := ""
	switch scope {
	case VisualProject:
		column = "project_id"
	case VideoProject:
		column = "video_editor_project_id"
	case GalgameProject:
		column = "galgame_project_id"
	case MotionProject:
		column = "motion_compositor_project_id"
	}
	if column == "" || owner == "" || !referenceID.MatchString(project) {
		return nil, fault.New(422, "invalid_project_scope", "素材项目范围无效")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+assetColumns+" FROM visual_assets WHERE owner_user_id=? AND "+column+"=? ORDER BY created_at,id", owner, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Asset{}
	for rows.Next() {
		asset, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		bindings := 0
		for _, bound := range []bool{asset.ProjectID.Valid, asset.VideoProjectID.Valid, asset.GalgameProjectID.Valid, asset.MotionProjectID.Valid} {
			if bound {
				bindings++
			}
		}
		if bindings != 1 {
			return nil, fault.New(409, "asset_scope_invalid", "原件项目归属冲突，请保留原件后核对")
		}
		out = append(out, asset)
	}
	return out, rows.Err()
}

const fileProjectionSet = ` FROM asset_reference_sets
 WHERE owner_user_id=? AND service_id=? AND resource_kind=? AND resource_id=?`

const pendingExistingIntents = ` FROM asset_reference_intents
 WHERE owner_user_id=? AND reference_set_id=? AND state='prepared' AND expected_resource_revision>=0`

// ProjectFileGuard is the publication fence, not a project revision or permission.
type ProjectFileGuard struct {
	Deleted bool
	Pending bool
}

// ReadProjectFileGuard reads the provider's own Assets database. A DB is
// sufficient for preflight only. Before publishing, pass the writing transaction
// and independently revalidate access. Missing sets return sql.ErrNoRows.
// A deleted set takes precedence and its intents are never queried.
func ReadProjectFileGuard(ctx context.Context, q rowQuery, owner, project string, scope ProjectScope) (ProjectFileGuard, error) {
	var service, kind string
	switch scope {
	case VisualProject:
		service, kind = "visual", "canvas"
	case VideoProject:
		service, kind = "video", "project"
	default:
		return ProjectFileGuard{}, fault.New(422, "invalid_project_scope", "素材项目范围无效")
	}
	var guard ProjectFileGuard
	var set string
	err := q.QueryRowContext(ctx, "SELECT id,deleted"+fileProjectionSet, owner, service, kind, project).Scan(&set, &guard.Deleted)
	if err != nil || guard.Deleted {
		return guard, err
	}
	// A mismatched historical intent label must not unblock publication
	// on this owner's set. Disclose only the presence of a pending update.
	err = q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+pendingExistingIntents+")", owner, set).Scan(&guard.Pending)
	return guard, err
}
