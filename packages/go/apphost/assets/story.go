package assets

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func storyScope(a Asset, project string) error {
	if a.MotionProjectID.Valid || a.VideoProjectID.Valid || (a.GalgameProjectID.Valid && a.GalgameProjectID.String != project) {
		return fault.New(422, "story_galgame_asset_scope", "不能引用其他工坊或其他 Galgame 工程的私有素材")
	}
	if a.ProjectID.Valid {
		return fault.New(422, "story_visual_asset_scope", "不能引用视觉工坊的私有素材")
	}
	return nil
}

// PrepareStoryReferences retains both current and historical files; only current
// files are described. This policy cannot rename files or delete a project.
func (s *Store) PrepareStoryReferences(ctx context.Context, owner string, change ReferenceChange) (ReferenceReceipt, error) {
	if change.Kind != "story" || change.MetadataAssets == nil || change.ProjectRemoval != nil {
		return ReferenceReceipt{}, referenceError("reference_policy_required", "剧情变更必须声明当前素材的描述范围")
	}
	return s.prepareReferences(ctx, owner, "galgame", change)
}
