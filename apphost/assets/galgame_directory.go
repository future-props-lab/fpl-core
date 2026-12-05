package assets

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
	"os"
	"path/filepath"
)

// GalgameProjectDirectory prepares only this store's verified project layout.
// The returned private path is for a local native opener, never an HTTP DTO.
func (s *Store) GalgameProjectDirectory(ctx context.Context, owner, project string) (string, error) {
	id, err := uuid.Parse(project)
	if err != nil || id.String() != project || !segment(owner) {
		return "", fault.New(404, "not_found", "项目文件夹不存在")
	}
	folder := ""
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := storyProjectScope(ctx, tx, owner, project); err != nil {
			return err
		}
		path := s.root
		for _, part := range []string{"accounts", owner, "applications", "galgame-workshop", "projects", project} {
			path = filepath.Join(path, part)
			if info, e := os.Lstat(path); e == nil && info.Mode()&os.ModeSymlink != 0 {
				return fault.New(409, "project_folder_missing", "项目文件夹不存在")
			} else if e != nil && !os.IsNotExist(e) {
				return fault.New(503, "folder_open_unavailable", "无法创建项目文件夹")
			}
		}
		for _, name := range []string{"assets", "derived", "exports"} {
			if info, e := os.Lstat(filepath.Join(path, name)); e == nil && info.Mode()&os.ModeSymlink != 0 {
				return fault.New(409, "project_folder_missing", "项目文件夹不存在")
			} else if e != nil && !os.IsNotExist(e) {
				return fault.New(503, "folder_open_unavailable", "无法创建项目文件夹")
			}
		}
		for _, name := range []string{"assets", "derived", "exports"} {
			if _, err := privateDirectories(s.root, "accounts", owner, "applications", "galgame-workshop", "projects", project, name); err != nil {
				return fault.New(503, "folder_open_unavailable", "无法创建项目文件夹")
			}
		}
		var err error
		folder, err = privateDirectories(s.root, "accounts", owner, "applications", "galgame-workshop", "projects", project)
		return err
	})
	return folder, err
}
