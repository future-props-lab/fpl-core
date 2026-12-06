package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// FinalizeVisualProjectRemoval runs only after the owning provider has durably
// deleted its project and delivered the final empty canvas reference decision.
// Retained/card/shared originals become library files with the same identity;
// unreferenced private originals use the ordinary recoverable deletion queue.
// It never deletes custody bytes or another provider's placement or pins.
func (s *Store) CheckVisualProjectRemoval(ctx context.Context, owner, project string) error {
	var n int
	if e := s.db.QueryRowContext(ctx, `SELECT count(*) FROM asset_visual_upload_stages WHERE owner_user_id=? AND project_id=? AND state NOT IN ('published','aborted')`, owner, project).Scan(&n); e != nil {
		return e
	}
	if n != 0 {
		return referenceError("project_upload_unconfirmed", "项目仍有上传结果正在确认")
	}
	if e := s.db.QueryRowContext(ctx, `SELECT count(*) FROM asset_upload_receipts WHERE owner_user_id=? AND json_valid(result) AND json_extract(result,'$.Format')='visual-project-file-upload-v1' AND json_extract(result,'$.Scope.Project')=? AND json_extract(result,'$.State') IN ('writing','staged')`, owner, project).Scan(&n); e != nil {
		return e
	}
	if n != 0 {
		return referenceError("project_upload_unconfirmed", "项目仍有上传结果正在确认")
	}
	return nil
}
func (s *Store) FinalizeVisualProjectRemoval(ctx context.Context, owner, project string, revision int64, retained []string) error {
	if owner == "" || !referenceID.MatchString(project) || revision < 1 || len(retained) > 10000 {
		return referenceError("project_removal_invalid", "项目删除范围无效")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var deleted bool
		var current int64
		err := tx.QueryRowContext(ctx, `SELECT resource_revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='visual' AND resource_kind='canvas' AND resource_id=?`, owner, project).Scan(&current, &deleted)
		if err != nil || !deleted || current != revision {
			return referenceError("project_removal_unconfirmed", "项目删除回执尚未确认")
		}
		var pending int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id IN (SELECT id FROM asset_reference_sets WHERE owner_user_id=? AND service_id='visual' AND resource_kind='canvas' AND resource_id=?) AND state='prepared'`, owner, owner, project).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return referenceError("project_removal_unconfirmed", "项目仍有未完成的素材变更")
		}
		// Check cross-owner/scope descendants before a folder FK could alter them.
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM visual_asset_folders f JOIN visual_asset_folders p ON f.parent_id=p.id WHERE p.owner_user_id=? AND p.project_id=? AND (f.owner_user_id<>? OR f.project_id IS NULL OR f.project_id<>?)`, owner, project, owner, project).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return referenceError("asset_scope_conflict", "项目文件夹存在其他范围的内容")
		}
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM visual_assets a JOIN visual_asset_folders f ON a.folder_id=f.id WHERE f.owner_user_id=? AND f.project_id=? AND (a.owner_user_id<>? OR a.project_id IS NULL OR a.project_id<>?)`, owner, project, owner, project).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return referenceError("asset_scope_conflict", "项目文件夹存在其他范围的素材")
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+assetColumns+" FROM visual_assets WHERE owner_user_id=? AND project_id=? ORDER BY id", owner, project)
		if err != nil {
			return err
		}
		originals := []Asset{}
		for rows.Next() {
			a, e := scanAsset(rows)
			if e != nil {
				rows.Close()
				return e
			}
			if a.VideoProjectID.Valid || a.GalgameProjectID.Valid || a.MotionProjectID.Valid {
				rows.Close()
				return referenceError("asset_scope_conflict", "项目原件归属冲突")
			}
			originals = append(originals, a)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM asset_visual_project_links WHERE owner_user_id=? AND project_id=?`, owner, project); err != nil {
			return err
		}
		for _, a := range originals {
			keep := slices.Contains(retained, a.ID)
			if !keep {
				e := protectDeletion(ctx, tx, a.ID)
				var f *fault.Error
				if e != nil {
					if !errors.As(e, &f) || f.Code != "asset_in_use" {
						return e
					}
					keep = true
				}
			}
			if keep {
				key, e := s.retainProjectOriginal(ctx, tx, a)
				if e != nil {
					return e
				}
				if _, err = tx.ExecContext(ctx, `UPDATE visual_assets SET project_id=NULL,folder_id=NULL,storage_key=?,revision=revision+1,updated_at=? WHERE owner_user_id=? AND id=?`, key, now(), owner, a.ID); err != nil {
					return err
				}
			} else {
				if err = scheduleDeletion(ctx, tx, a); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM visual_assets WHERE owner_user_id=? AND id=?`, owner, a.ID); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM visual_asset_folders WHERE owner_user_id=? AND project_id=?`, owner, project)
		return err
	})
}

// Publish a durable library copy before changing placement. A rollback keeps the
// project original authoritative; a retry verifies the same destination bytes.
func (s *Store) retainProjectOriginal(ctx context.Context, tx *sql.Tx, a Asset) (string, error) {
	if a.StorageVersion != 2 {
		return a.StorageKey, nil
	}
	path, err := s.path(a)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	source, _, err := s.openOriginal(path, info, a)
	if err != nil {
		return "", err
	}
	defer source.Close()
	dir, err := privateDirectories(s.root, "accounts", a.OwnerID, "library", "assets")
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte("project-retained\x00" + a.OwnerID + "\x00" + a.ID + "\x00" + a.StorageKey))
	key := "retained-" + hex.EncodeToString(sum[:])
	temp, err := os.CreateTemp(dir, ".retained-")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(temp, hash), source)
	if err != nil {
		return "", err
	}
	if n != a.ByteSize {
		return "", errors.New("retained original size changed")
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = temp.Sync(); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, key)
	if err = os.Link(temp.Name(), dest); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	copy := a
	copy.ProjectID = sql.NullString{}
	copy.FolderID = sql.NullString{}
	copy.StorageKey = key
	verifiedPath, err := s.path(copy)
	if err != nil {
		return "", err
	}
	verifiedInfo, err := os.Lstat(verifiedPath)
	if err != nil {
		return "", err
	}
	fd, _, err := s.openOriginal(verifiedPath, verifiedInfo, copy)
	if err != nil {
		return "", err
	}
	check := sha256.New()
	count, err := io.Copy(check, fd)
	fd.Close()
	if err != nil {
		return "", err
	}
	if count != n || hex.EncodeToString(check.Sum(nil)) != hex.EncodeToString(hash.Sum(nil)) {
		return "", errors.New("retained original digest changed")
	}
	directory, err := os.Open(dir)
	if err != nil {
		return "", err
	}
	err = directory.Sync()
	directory.Close()
	if err != nil {
		return "", err
	}
	// This is cleanup of the old physical copy, not deletion of its identity.
	// The worker refuses it while the old storage key remains authoritative.
	raw, err := json.Marshal(snapshot(a))
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO asset_file_deletions(id,owner_user_id,asset_id,asset_snapshot,status,error_code,created_at,updated_at) VALUES(?,?,?,?,'queued','',?,?) ON CONFLICT(id) DO NOTHING`, "retained-"+hex.EncodeToString(sum[:]), a.OwnerID, a.ID, string(raw), now(), now())
	return key, err
}
