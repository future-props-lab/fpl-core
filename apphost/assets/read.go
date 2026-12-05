// Package assets provides the shared local Assets component for independent applications.
// Callers supply their own owned database and root; this package discovers no sibling storage.
package assets

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type Asset struct {
	ID                                                           string         `json:"id"`
	OwnerID                                                      string         `json:"-"`
	OriginalFilename                                             string         `json:"original_filename"`
	DisplayName                                                  string         `json:"display_name"`
	Kind                                                         string         `json:"media_kind"`
	MIMEType                                                     string         `json:"mime_type"`
	ByteSize                                                     int64          `json:"byte_size"`
	Revision                                                     int64          `json:"revision"`
	StorageKey                                                   string         `json:"-"`
	StorageVersion                                               int64          `json:"-"`
	ProjectID, GalgameProjectID, VideoProjectID, MotionProjectID sql.NullString `json:"-"`
	FolderID                                                     sql.NullString `json:"-"`
	CreatedAt, UpdatedAt                                         string         `json:"-"`
}
type Store struct {
	db         *sql.DB
	root       string
	uploadGate chan struct{}
	policies   map[string]ReferencePolicy
	imported   ImportedOriginals
}

func New(ctx context.Context, db *sql.DB, root string, policies ...PolicyDeclaration) (*Store, error) {
	if err := Check(ctx, db); err != nil {
		return nil, err
	}
	return newCheckedStore(db, root, policies...)
}

func newCheckedStore(db *sql.DB, root string, policies ...PolicyDeclaration) (*Store, error) {
	canonical, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	declared, err := validatePolicies(policies)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, root: canonical, uploadGate: make(chan struct{}, 1), policies: declared}, nil
}
func (s *Store) Describe(ctx context.Context, owner, id string) (Asset, error) {
	return describe(ctx, s.db, owner, id)
}

const assetColumns = "id,owner_user_id,original_filename,display_name,media_kind,mime_type,byte_size,revision,storage_key,storage_version,project_id,galgame_project_id,video_editor_project_id,motion_compositor_project_id,folder_id,CAST(created_at AS TEXT),CAST(updated_at AS TEXT)"

type rowQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type scanner interface{ Scan(...any) error }

func scanAsset(row scanner) (Asset, error) {
	var a Asset
	err := row.Scan(&a.ID, &a.OwnerID, &a.OriginalFilename, &a.DisplayName, &a.Kind, &a.MIMEType, &a.ByteSize, &a.Revision, &a.StorageKey, &a.StorageVersion, &a.ProjectID, &a.GalgameProjectID, &a.VideoProjectID, &a.MotionProjectID, &a.FolderID, &a.CreatedAt, &a.UpdatedAt)
	if err == sql.ErrNoRows {
		return a, fault.New(404, "not_found", "文件不存在")
	}
	return a, err
}
func describe(ctx context.Context, q rowQuery, owner, id string) (Asset, error) {
	return scanAsset(q.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM visual_assets WHERE owner_user_id=? AND id=?", owner, id))
}
func segment(value string) bool {
	return value != "" && value != "." && value != ".." && filepath.Base(value) == value && !strings.ContainsAny(value, "/\\\x00")
}
func (s *Store) candidate(a Asset) (string, error) {
	if a.StorageVersion > 2 {
		return "", fault.New(503, "imported_original_unavailable", "迁入原件不能按本地存储路径读取或删除")
	}
	if !segment(a.OwnerID) || !segment(a.StorageKey) {
		return "", fmt.Errorf("资源存储标识无效")
	}
	parts := []string{s.root, "accounts", a.OwnerID}
	if a.StorageVersion < 2 {
		parts = append(parts, "legacy-assets")
	} else {
		projects := []struct {
			name string
			id   sql.NullString
		}{{"visual-workshop", a.ProjectID}, {"galgame-workshop", a.GalgameProjectID}, {"video-editor", a.VideoProjectID}, {"motion-compositor", a.MotionProjectID}}
		count := 0
		for _, p := range projects {
			if p.id.Valid {
				if !segment(p.id.String) {
					return "", fmt.Errorf("项目存储标识无效")
				}
				count++
				parts = append(parts, "applications", p.name, "projects", p.id.String, "assets")
			}
		}
		if count > 1 {
			return "", fmt.Errorf("资源存在冲突的项目归属")
		}
		if count == 0 {
			parts = append(parts, "library", "assets")
		}
	}
	parts = append(parts, a.StorageKey)
	path := filepath.Join(parts...)
	return path, nil
}
func (s *Store) path(a Asset) (string, error) {
	path, err := s.candidate(a)
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if canonical != path {
		return "", fault.New(422, "asset_integrity", "资源路径包含符号链接")
	}
	return path, nil
}
func (s *Store) Content(ctx context.Context, owner, id string) (*os.File, Asset, error) {
	a, err := s.Describe(ctx, owner, id)
	if err != nil {
		return nil, a, err
	}
	if a.StorageVersion == ImportedStorageVersion {
		return s.importedContent(ctx, a)
	}
	path, err := s.path(a)
	if err != nil {
		return nil, a, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.ByteSize {
		return nil, a, fault.New(422, "asset_integrity", "文件不可用或大小不匹配")
	}
	return s.openOriginal(path, info, a)
}

func (s *Store) openOriginal(path string, info fs.FileInfo, a Asset) (*os.File, Asset, error) {
	relative, err := filepath.Rel(s.root, path)
	if err != nil {
		return nil, a, err
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, a, err
	}
	defer root.Close()
	f, err := root.OpenFile(relative, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, a, err
	}
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || actual.Size() != a.ByteSize || !os.SameFile(info, actual) {
		f.Close()
		return nil, a, fault.New(422, "asset_integrity", "文件在读取前已变化")
	}
	return f, a, nil
}
