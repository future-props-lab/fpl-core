package assets

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/google/uuid"
)

type File struct {
	ID               string  `json:"id"`
	ProjectID        *string `json:"project_id"`
	FolderID         *string `json:"folder_id"`
	OriginalFilename string  `json:"original_filename"`
	DisplayName      string  `json:"display_name"`
	Kind             string  `json:"media_kind"`
	MIMEType         string  `json:"mime_type"`
	ByteSize         int64   `json:"byte_size"`
	Revision         int64   `json:"revision"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
	Source           string  `json:"source"`
	IsReference      bool    `json:"is_reference"`
	ReferenceID      *string `json:"reference_id"`
}

func optionalString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}
func isoTime(value string) string {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999 -0700 MST"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC().Format("2006-01-02T15:04:05.000000Z")
		}
	}
	return value
}
func now() string {
	return time.Now().UTC().Truncate(time.Microsecond).Format("2006-01-02T15:04:05.000000Z")
}
func displayName(value, filename string) string {
	value = textutil.Trim(value)
	ext := filepath.Ext(filename)
	if ext != "" && len(value) > len(ext) && strings.HasSuffix(strings.ToLower(value), strings.ToLower(ext)) {
		if trimmed := textutil.Trim(value[:len(value)-len(ext)]); trimmed != "" {
			return trimmed
		}
	}
	return value
}
func (a Asset) File() File {
	source := "library"
	if a.ProjectID.Valid {
		source = "project"
	}
	return File{ID: a.ID, ProjectID: optionalString(a.ProjectID), FolderID: optionalString(a.FolderID), OriginalFilename: a.OriginalFilename, DisplayName: displayName(a.DisplayName, a.OriginalFilename), Kind: a.Kind, MIMEType: a.MIMEType, ByteSize: a.ByteSize, Revision: a.Revision, CreatedAt: isoTime(a.CreatedAt), UpdatedAt: isoTime(a.UpdatedAt), Source: source}
}
func isLibrary(a Asset) bool {
	return !a.ProjectID.Valid && !a.GalgameProjectID.Valid && !a.VideoProjectID.Valid && !a.MotionProjectID.Valid
}
func libraryOnly(a Asset) error {
	if !isLibrary(a) {
		return fault.New(409, "scope_mismatch", "项目素材需要通过所属项目管理")
	}
	return nil
}
func cleanName(value string, max int) (string, error) {
	if utf8.RuneCountInString(value) > max || textutil.Trim(value) == "" {
		return "", fault.New(422, "validation_error", "名称不能为空或超过长度限制")
	}
	return textutil.Trim(value), nil
}

type LibraryQuery struct {
	FolderID          *string
	Query, Kind, Sort string
	IncludeSVG        bool
}

func (s *Store) Library(ctx context.Context, owner string, input LibraryQuery) ([]File, error) {
	result := []File{}
	if owner == "" || utf8.RuneCountInString(input.Query) > 255 || (input.Sort != "" && input.Sort != "name" && input.Sort != "updated") {
		return nil, fault.New(422, "validation_error", "文件查询参数无效")
	}
	if input.Kind != "" && input.Kind != "image" && input.Kind != "video" && input.Kind != "audio" && input.Kind != "font" && input.Kind != "document" {
		return nil, fault.New(422, "validation_error", "文件类型无效")
	}
	if err := validateFolder(ctx, s.db, owner, input.FolderID); err != nil {
		return nil, err
	}
	query := "SELECT " + assetColumns + " FROM visual_assets WHERE owner_user_id=? AND project_id IS NULL AND galgame_project_id IS NULL AND video_editor_project_id IS NULL AND motion_compositor_project_id IS NULL AND folder_id IS ?"
	args := []any{owner, input.FolderID}
	if !input.IncludeSVG {
		query += " AND mime_type!='image/svg+xml'"
	}
	if input.Query != "" {
		query += " AND lower(display_name) LIKE lower(?)"
		args = append(args, "%"+textutil.Trim(input.Query)+"%")
	}
	if input.Kind != "" {
		query += " AND media_kind=?"
		args = append(args, input.Kind)
	}
	if input.Sort == "name" {
		query += " ORDER BY display_name COLLATE NOCASE,id"
	} else {
		query += " ORDER BY updated_at DESC,id"
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, a.File())
	}
	return result, rows.Err()
}

type FilePatch struct {
	Expected    *int64  `json:"expected_revision"`
	DisplayName *string `json:"display_name"`
	FolderID    *string `json:"folder_id"`
	Root        bool    `json:"move_to_root"`
}

func (s *Store) PatchLibraryFile(ctx context.Context, owner, id string, in FilePatch) (File, error) {
	var result File
	if in.Expected == nil || *in.Expected < 0 || (in.DisplayName == nil && in.FolderID == nil && !in.Root) || (in.FolderID != nil && in.Root) {
		return result, fault.New(422, "validation_error", "文件修改字段无效")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		a, err := describe(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if err := libraryOnly(a); err != nil {
			return err
		}
		if a.Revision != *in.Expected {
			return fault.Revision(*in.Expected, a.Revision, a.File())
		}
		if in.DisplayName != nil {
			name, err := cleanName(*in.DisplayName, 255)
			if err != nil {
				return err
			}
			a.DisplayName = displayName(name, a.OriginalFilename)
		}
		if in.FolderID != nil || in.Root {
			if err := validateFolder(ctx, tx, owner, in.FolderID); err != nil {
				return err
			}
			a.FolderID = sql.NullString{}
			if in.FolderID != nil {
				a.FolderID = sql.NullString{String: *in.FolderID, Valid: true}
			}
		}
		a.Revision++
		a.UpdatedAt = now()
		_, err = tx.ExecContext(ctx, "UPDATE visual_assets SET display_name=?,folder_id=?,revision=?,updated_at=? WHERE id=? AND owner_user_id=?", a.DisplayName, optionalString(a.FolderID), a.Revision, a.UpdatedAt, id, owner)
		result = a.File()
		return err
	})
	return result, err
}

type Folder struct {
	ID        string  `json:"id"`
	ProjectID *string `json:"project_id"`
	ParentID  *string `json:"parent_id"`
	Name      string  `json:"name"`
	Revision  int64   `json:"revision"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

func folder(ctx context.Context, q rowQuery, owner, id string) (Folder, error) {
	var f Folder
	var project, parent sql.NullString
	err := q.QueryRowContext(ctx, "SELECT id,project_id,parent_id,name,revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT) FROM visual_asset_folders WHERE owner_user_id=? AND id=?", owner, id).Scan(&f.ID, &project, &parent, &f.Name, &f.Revision, &f.CreatedAt, &f.UpdatedAt)
	if err == sql.ErrNoRows {
		return f, fault.New(404, "not_found", "文件夹不存在")
	}
	if err != nil {
		return f, err
	}
	if project.Valid {
		return f, fault.New(409, "scope_mismatch", "项目文件夹需要通过所属项目管理")
	}
	f.ParentID = optionalString(parent)
	f.CreatedAt = isoTime(f.CreatedAt)
	f.UpdatedAt = isoTime(f.UpdatedAt)
	return f, nil
}
func validateFolder(ctx context.Context, q rowQuery, owner string, id *string) error {
	if id == nil {
		return nil
	}
	_, err := folder(ctx, q, owner, *id)
	return err
}
func (s *Store) Folders(ctx context.Context, owner string) ([]Folder, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,project_id,parent_id,name,revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT) FROM visual_asset_folders WHERE owner_user_id=? AND project_id IS NULL ORDER BY name COLLATE NOCASE,id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Folder{}
	for rows.Next() {
		var f Folder
		var project, parent sql.NullString
		if err := rows.Scan(&f.ID, &project, &parent, &f.Name, &f.Revision, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		f.ParentID = optionalString(parent)
		f.CreatedAt = isoTime(f.CreatedAt)
		f.UpdatedAt = isoTime(f.UpdatedAt)
		result = append(result, f)
	}
	return result, rows.Err()
}
func folderDepth(ctx context.Context, q rowQuery, owner string, parent *string, forbidden string) (int, error) {
	seen := map[string]bool{}
	depth := 0
	for parent != nil {
		if seen[*parent] || *parent == forbidden {
			return 0, fault.New(422, "folder_cycle", "文件夹不能移动到自身或后代中")
		}
		seen[*parent] = true
		f, err := folder(ctx, q, owner, *parent)
		if err != nil {
			return 0, err
		}
		depth++
		if depth > 5 {
			return 0, fault.New(422, "folder_depth_exceeded", "文件夹最多支持五层")
		}
		parent = f.ParentID
	}
	return depth, nil
}
func (s *Store) CreateLibraryFolder(ctx context.Context, owner, name string, parent *string) (Folder, error) {
	var result Folder
	if !segment(owner) {
		return result, fault.New(422, "validation_error", "账号范围无效")
	}
	name, err := cleanName(name, 120)
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		depth, err := folderDepth(ctx, tx, owner, parent, "")
		if err != nil {
			return err
		}
		if depth >= 5 {
			return fault.New(422, "folder_depth_exceeded", "文件夹最多支持五层")
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM visual_asset_folders WHERE owner_user_id=? AND project_id IS NULL AND parent_id IS ? AND lower(name)=lower(?)", owner, parent, name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			return fault.New(409, "name_conflict", "同一目录下已存在同名文件夹")
		}
		stamp := now()
		result = Folder{ID: uuid.NewString(), ParentID: parent, Name: name, CreatedAt: stamp, UpdatedAt: stamp}
		_, err = tx.ExecContext(ctx, "INSERT INTO visual_asset_folders(id,owner_user_id,project_id,parent_id,name,revision,created_at,updated_at) VALUES(?,?,NULL,?,?,0,?,?)", result.ID, owner, parent, name, stamp, stamp)
		return err
	})
	return result, err
}

type FolderPatch struct {
	Expected *int64  `json:"expected_revision"`
	Name     *string `json:"name"`
	ParentID *string `json:"parent_id"`
	Root     bool    `json:"move_to_root"`
}

func (s *Store) PatchLibraryFolder(ctx context.Context, owner, id string, in FolderPatch) (Folder, error) {
	var result Folder
	if in.Expected == nil || *in.Expected < 0 || (in.Name == nil && in.ParentID == nil && !in.Root) || (in.ParentID != nil && in.Root) {
		return result, fault.New(422, "validation_error", "文件夹修改字段无效")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		f, err := folder(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if f.Revision != *in.Expected {
			return fault.Revision(*in.Expected, f.Revision, f)
		}
		if in.Name != nil {
			name, err := cleanName(*in.Name, 120)
			if err != nil {
				return err
			}
			f.Name = name
		}
		if in.ParentID != nil || in.Root {
			parentDepth, err := folderDepth(ctx, tx, owner, in.ParentID, id)
			if err != nil {
				return err
			}
			var height int
			err = tx.QueryRowContext(ctx, `WITH RECURSIVE descendants(id,level) AS (SELECT ?,1 UNION ALL SELECT f.id,d.level+1 FROM visual_asset_folders f JOIN descendants d ON f.parent_id=d.id WHERE f.owner_user_id=? AND f.project_id IS NULL AND d.level<7) SELECT max(level) FROM descendants`, id, owner).Scan(&height)
			if err != nil {
				return err
			}
			if parentDepth+height > 5 {
				return fault.New(422, "folder_depth_exceeded", "文件夹最多支持五层")
			}
			f.ParentID = in.ParentID
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM visual_asset_folders WHERE owner_user_id=? AND project_id IS NULL AND parent_id IS ? AND lower(name)=lower(?) AND id!=?", owner, f.ParentID, f.Name, id).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			return fault.New(409, "name_conflict", "同一目录下已存在同名文件夹")
		}
		f.Revision++
		f.UpdatedAt = now()
		_, err = tx.ExecContext(ctx, "UPDATE visual_asset_folders SET name=?,parent_id=?,revision=?,updated_at=? WHERE id=? AND owner_user_id=?", f.Name, f.ParentID, f.Revision, f.UpdatedAt, id, owner)
		result = f
		return err
	})
	return result, err
}
