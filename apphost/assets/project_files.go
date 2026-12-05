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
