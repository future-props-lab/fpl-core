package assets

import (
	"context"
)

// VideoProjectFolder returns only the authenticated provider's own registered
// local folder. No caller-supplied filesystem path reaches the native opener.
func (s *Store) VideoProjectFolder(ctx context.Context, owner, project string) (string, error) {
	if !segment(owner) || !referenceID.MatchString(project) {
		return "", referenceError("project_folder_invalid", "项目文件夹范围无效")
	}
	var deleted bool
	if err := s.db.QueryRowContext(ctx, `SELECT deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='video' AND resource_kind='project' AND resource_id=?`, owner, project).Scan(&deleted); err != nil || deleted {
		return "", referenceError("project_folder_unavailable", "项目文件夹不可用")
	}
	return privateDirectories(s.root, "accounts", owner, "applications", "video-editor", "projects", project)
}
