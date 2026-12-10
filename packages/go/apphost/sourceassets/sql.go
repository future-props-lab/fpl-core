package sourceassets

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"time"
)

type query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func resultAsset(ctx context.Context, q query, owner, id string) (assets.Asset, error) {
	var a assets.Asset
	err := q.QueryRowContext(ctx, `SELECT id,owner_user_id,original_filename,display_name,media_kind,mime_type,byte_size,revision,storage_key,storage_version,project_id,galgame_project_id,video_editor_project_id,motion_compositor_project_id,folder_id,CAST(created_at AS TEXT),CAST(updated_at AS TEXT) FROM visual_assets WHERE owner_user_id=? AND id=?`, owner, id).Scan(&a.ID, &a.OwnerID, &a.OriginalFilename, &a.DisplayName, &a.Kind, &a.MIMEType, &a.ByteSize, &a.Revision, &a.StorageKey, &a.StorageVersion, &a.ProjectID, &a.GalgameProjectID, &a.VideoProjectID, &a.MotionProjectID, &a.FolderID, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}
func stamp() string { return time.Now().UTC().Format("2006-01-02 15:04:05.999999") }
func validApplication(v string) bool {
	switch v {
	case "dsh-visual-workshop", "dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop":
		return true
	}
	return false
}
