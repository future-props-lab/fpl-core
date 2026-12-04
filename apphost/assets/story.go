package assets

import (
	"context"
	"github.com/future-props-lab/fpl-kit/fault"
)

// Description is public metadata. It never contains a private path or owner identifier.
type Description struct {
	ID               string `json:"id"`
	OriginalFilename string `json:"original_filename"`
	MIMEType         string `json:"mime_type"`
	Kind             string `json:"media_kind"`
	ByteSize         int64  `json:"byte_size"`
	Revision         int64  `json:"revision"`
}

func (a Asset) Description() Description {
	return Description{a.ID, a.OriginalFilename, a.MIMEType, a.Kind, a.ByteSize, a.Revision}
}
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
