package assets

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type removedAsset struct {
	Owner   string  `json:"owner_user_id"`
	Key     string  `json:"storage_key"`
	Version int64   `json:"storage_version"`
	Project *string `json:"project_id"`
	Galgame *string `json:"galgame_project_id"`
	Video   *string `json:"video_editor_project_id"`
	Motion  *string `json:"motion_compositor_project_id"`
}

func snapshot(a Asset) removedAsset {
	return removedAsset{a.OwnerID, a.StorageKey, a.StorageVersion, optionalString(a.ProjectID), optionalString(a.GalgameProjectID), optionalString(a.VideoProjectID), optionalString(a.MotionProjectID)}
}
func nullable(value *string) sql.NullString {
	if value == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *value, Valid: true}
}
func protectDeletion(ctx context.Context, tx *sql.Tx, id string) error {
	for _, table := range []string{"asset_reference_pins", "asset_prepared_pins", "asset_visual_project_links", "asset_dedupe_canonical_pins"} {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE asset_id=?", id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fault.New(409, "asset_in_use", "素材仍被应用、历史或恢复操作引用")
		}
	}
	return nil
}
func scheduleDeletion(ctx context.Context, tx *sql.Tx, a Asset) error {
	if err := protectDeletion(ctx, tx, a.ID); err != nil {
		return err
	}
	raw, err := json.Marshal(snapshot(a))
	if err != nil {
		return err
	}
	stamp := now()
	_, err = tx.ExecContext(ctx, "INSERT INTO asset_file_deletions(id,owner_user_id,asset_id,asset_snapshot,status,error_code,created_at,updated_at) VALUES(?,?,?,?,'queued','',?,?)", uuid.NewString(), a.OwnerID, a.ID, string(raw), stamp, stamp)
	return err
}

// DeleteLibraryFile journals the exact original in the metadata transaction; physical cleanup is recoverable.
func (s *Store) DeleteLibraryFile(ctx context.Context, owner, id string, expected int64) error {
	if expected < 0 {
		return fault.New(422, "validation_error", "需要有效的文件修订版本")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		a, err := describe(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if err := libraryOnly(a); err != nil {
			return err
		}
		if a.Revision != expected {
			return fault.Revision(expected, a.Revision, a.File())
		}
		if err := scheduleDeletion(ctx, tx, a); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM visual_assets WHERE id=? AND owner_user_id=?", id, owner)
		return err
	})
}
func (s *Store) DeleteLibraryFolder(ctx context.Context, owner, id string, expected int64) error {
	if expected < 0 {
		return fault.New(422, "validation_error", "需要有效的文件夹修订版本")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		f, err := folder(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if f.Revision != expected {
			return fault.Revision(expected, f.Revision, f)
		}
		// Traverse every descendant, including malformed foreign rows, so cascades can never cross ownership.
		rows, err := tx.QueryContext(ctx, `WITH RECURSIVE descendants(id) AS (SELECT ? UNION SELECT f.id FROM visual_asset_folders f JOIN descendants d ON f.parent_id=d.id) SELECT f.id,f.owner_user_id,f.project_id FROM visual_asset_folders f JOIN descendants d ON f.id=d.id`, id)
		if err != nil {
			return err
		}
		ids := []string{}
		for rows.Next() {
			var identity, account string
			var project sql.NullString
			if err := rows.Scan(&identity, &account, &project); err != nil {
				rows.Close()
				return err
			}
			if account != owner || project.Valid {
				rows.Close()
				return fault.New(409, "scope_mismatch", "文件夹子树存在冲突的归属")
			}
			ids = append(ids, identity)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		originals := []Asset{}
		for _, folderID := range ids {
			rows, err := tx.QueryContext(ctx, "SELECT "+assetColumns+" FROM visual_assets WHERE folder_id=?", folderID)
			if err != nil {
				return err
			}
			for rows.Next() {
				a, err := scanAsset(rows)
				if err != nil {
					rows.Close()
					return err
				}
				if a.OwnerID != owner || !isLibrary(a) {
					rows.Close()
					return fault.New(409, "scope_mismatch", "文件夹中存在其他范围的素材")
				}
				originals = append(originals, a)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			var links int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_visual_project_links WHERE folder_id=?", folderID).Scan(&links); err != nil {
				return err
			}
			if links > 0 {
				return fault.New(409, "asset_in_use", "文件夹仍被项目引用")
			}
		}
		for _, a := range originals {
			if err := scheduleDeletion(ctx, tx, a); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM visual_asset_folders WHERE id=? AND owner_user_id=?", id, owner)
		return err
	})
}
func (s *Store) removeOriginal(ctx context.Context, owner string, snapshot removedAsset) error {
	if snapshot.Owner != owner || !segment(owner) || !segment(snapshot.Key) {
		return errors.New("invalid deletion ownership")
	}
	// Imported bytes belong to the immutable Core custody receipt. Removing a
	// provider's metadata never grants permission to unlink that shared source.
	if snapshot.Version == ImportedStorageVersion {
		return nil
	}
	// Even a stale cleanup record must never unlink a currently owned original.
	var active int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM visual_assets WHERE storage_key=?", snapshot.Key).Scan(&active); err != nil {
		return err
	}
	if active > 0 {
		return errors.New("original is still active")
	}
	a := Asset{OwnerID: owner, StorageKey: snapshot.Key, StorageVersion: snapshot.Version, ProjectID: nullable(snapshot.Project), GalgameProjectID: nullable(snapshot.Galgame), VideoProjectID: nullable(snapshot.Video), MotionProjectID: nullable(snapshot.Motion)}
	path, err := s.candidate(a)
	if err != nil {
		return err
	}
	account := filepath.Join(s.root, "accounts", owner)
	if _, err := privatefile.CheckRoot(account); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	relative, err := filepath.Rel(account, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return errors.New("deletion path escapes owner")
	}
	root, err := os.OpenRoot(account)
	if err != nil {
		return err
	}
	defer root.Close()
	current := ""
	parts := strings.Split(relative, string(filepath.Separator))
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("deletion path contains symlink")
		}
		if index == len(parts)-1 && !info.Mode().IsRegular() {
			return errors.New("original is not a regular file")
		}
	}
	if err := root.Remove(relative); err != nil && !os.IsNotExist(err) {
		return err
	}
	parent, err := root.Open(filepath.Dir(relative))
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

// CleanupOnce settles only committed deletion records; it never guesses business outcomes or removes directories.
func (s *Store) CleanupOnce(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, fault.New(422, "validation_error", "清理批量大小无效")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,owner_user_id,asset_snapshot FROM asset_file_deletions WHERE status='queued' ORDER BY created_at,id LIMIT ?", limit)
	if err != nil {
		return 0, err
	}
	type pending struct{ id, owner, body string }
	items := []pending{}
	for rows.Next() {
		var item pending
		if err := rows.Scan(&item.id, &item.owner, &item.body); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	completed := 0
	failures := []error{}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return completed, err
		}
		var snapshot removedAsset
		decoder := json.NewDecoder(bytes.NewReader([]byte(item.body)))
		decoder.DisallowUnknownFields()
		err := decoder.Decode(&snapshot)
		if !json.Valid([]byte(item.body)) {
			err = errors.New("invalid deletion snapshot")
		}
		if err == nil {
			err = s.removeOriginal(ctx, item.owner, snapshot)
		}
		status, code := "completed", ""
		if err != nil {
			status = "queued"
			code = "file_cleanup_failed"
			failures = append(failures, errors.New("原件清理待核对"))
		}
		result, saveError := s.db.ExecContext(ctx, "UPDATE asset_file_deletions SET status=?,error_code=?,updated_at=? WHERE id=? AND owner_user_id=? AND status='queued'", status, code, now(), item.id, item.owner)
		if saveError != nil {
			return completed, saveError
		}
		if status == "completed" {
			count, err := result.RowsAffected()
			if err != nil {
				return completed, err
			}
			completed += int(count)
		}
	}
	return completed, errors.Join(failures...)
}
func (s *Store) RunCleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.CleanupOnce(ctx, 100)
		}
	}
}
