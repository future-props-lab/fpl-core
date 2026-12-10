package custody

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

const presentationSQL = `
CREATE TABLE custody_original_validations (
 owner TEXT NOT NULL, asset_id TEXT NOT NULL, binding BLOB NOT NULL, binding_sha256 TEXT NOT NULL,
 PRIMARY KEY(owner,asset_id),
 FOREIGN KEY(owner,asset_id) REFERENCES custody_aliases(owner,asset_id) ON DELETE RESTRICT
);`

// OriginalValidation records byte-preserving format validation of one historical
// alias. It changes neither its archive policy nor its source/import receipt.
// It is not an application projection, activation or permission to read content.
type OriginalValidation struct {
	Policy      string `json:"policy"`
	Owner       string `json:"owner"`
	AssetID     string `json:"asset_id"`
	AliasSHA256 string `json:"alias_sha256"`
	SHA256      string `json:"sha256"`
	ByteSize    int64  `json:"byte_size"`
	MIME        string `json:"mime"`
	Kind        string `json:"kind"`
}

func validationFor(a Alias, info mediafile.Info) OriginalValidation {
	return validationForPolicy(a, info, "byte-preserving-original-v1")
}
func validationForPolicy(a Alias, info mediafile.Info, policy string) OriginalValidation {
	raw, _ := json.Marshal(a)
	return OriginalValidation{policy, a.Owner, a.ID, digest(raw), a.Blob.SHA256, a.Blob.ByteSize, info.MIME, info.Kind}
}

func originalValidation(ctx context.Context, db projectionReader, a Alias) (OriginalValidation, error) {
	var raw []byte
	var sha string
	e := db.QueryRowContext(ctx, `SELECT CASE WHEN length(binding)<=4096 THEN binding END,binding_sha256 FROM custody_original_validations WHERE owner=? AND asset_id=?`, a.Owner, a.ID).Scan(&raw, &sha)
	if e != nil {
		return OriginalValidation{}, e
	}
	var v OriginalValidation
	if json.Unmarshal(raw, &v) != nil {
		return v, invalid("原件呈现证明损坏")
	}
	canonical, _ := json.Marshal(v)
	if v.Policy != "byte-preserving-original-v1" && (v.Policy != "preserved-safe-svg-v1" || strings.ToLower(filepath.Ext(a.Filename)) != ".svg" || v.MIME != "image/svg+xml" || v.Kind != "image") {
		return v, invalid("原件校验策略未确认")
	}
	want := validationForPolicy(a, mediafile.Info{MIME: v.MIME, Kind: v.Kind}, v.Policy)
	if !bytes.Equal(canonical, raw) || digest(raw) != sha || v != want || v.MIME == "" || v.Kind == "" {
		return OriginalValidation{}, fault.New(409, "custody_validation_conflict", "原件呈现证明与保全别名不符")
	}
	return v, nil
}

// openAliasBytes uses only the component's checked physical registry. It does
// not follow source paths, normalize bytes, copy originals or grant app access.
func (s *Store) openAliasBytes(ctx context.Context, db *sql.DB, a Alias) (*os.File, error) {
	var id string
	var size int64
	if e := db.QueryRowContext(ctx, `SELECT asset_id,byte_size FROM custody_blobs WHERE owner=? AND sha256=?`, a.Owner, a.Blob.SHA256).Scan(&id, &size); e != nil {
		return nil, e
	}
	if size != a.Blob.ByteSize {
		return nil, invalid("保全原件长度不符")
	}
	store, e := assets.NewWithMigrations(ctx, db, filepath.Join(s.root, "objects"), Registry())
	if e != nil {
		return nil, e
	}
	f, physical, e := store.Content(ctx, a.Owner, id)
	if e != nil {
		return nil, e
	}
	if physical.OwnerID != a.Owner || physical.ByteSize != size || physical.ProjectID.Valid || physical.GalgameProjectID.Valid || physical.VideoProjectID.Valid || physical.MotionProjectID.Valid || physical.FolderID.Valid {
		f.Close()
		return nil, invalid("保全原件物理范围不符")
	}
	return f, nil
}

// ValidateOriginal is explicit stopped maintenance. The trusted migration caller
// must authorize the exact alias at both edges. Successful format/SHA validation
// permits a later independently verified provider projection; it alone opens no
// account or content path. Unsupported/normalization-required originals remain
// archive-only, with their original bytes and all old receipts intact.
func (s *Store) ValidateOriginal(ctx context.Context, owner, id string, maxBytes int64, authorize func(context.Context, Alias) error) (OriginalValidation, error) {
	return s.validateOriginal(ctx, owner, id, maxBytes, authorize, false)
}

// ValidatePreservedOriginal is explicit stopped migration. It adds a separate,
// durable safe-SVG policy without rewriting the original or relaxing uploads.
func (s *Store) ValidatePreservedOriginal(ctx context.Context, owner, id string, maxBytes int64, authorize func(context.Context, Alias) error) (OriginalValidation, error) {
	return s.validateOriginal(ctx, owner, id, maxBytes, authorize, true)
}
func (s *Store) validateOriginal(ctx context.Context, owner, id string, maxBytes int64, authorize func(context.Context, Alias) error, preserved bool) (OriginalValidation, error) {
	if s == nil || !segment(owner) || !validAssetID(id) || maxBytes <= 0 || authorize == nil {
		return OriginalValidation{}, invalid("明确迁入核验授权或容量缺失")
	}
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return OriginalValidation{}, os.ErrClosed
	}
	db, e := s.stableDB(ctx)
	if e != nil {
		s.mu.RUnlock()
		return OriginalValidation{}, e
	}
	a, e := aliasFrom(ctx, db, owner, id)
	var f *os.File
	if e == nil {
		f, e = s.openAliasBytes(ctx, db, a)
	}
	e = errors.Join(e, db.Close())
	s.mu.RUnlock()
	if e != nil {
		if f != nil {
			f.Close()
		}
		return OriginalValidation{}, e
	}
	defer f.Close()
	if e = authorize(ctx, a); e != nil {
		return OriginalValidation{}, e
	}
	before, e := f.Stat()
	if e != nil {
		return OriginalValidation{}, e
	}
	info, e := mediafile.ValidateOriginalReader(ctx, a.Filename, a.MIME, readerAt{ctx, f}, a.Blob.ByteSize, maxBytes)
	policy := "byte-preserving-original-v1"
	var problem *fault.Error
	if preserved && errors.As(e, &problem) && problem.Code == "original_normalization_required" {
		info, e = mediafile.ValidatePreservedOriginalReader(ctx, a.Filename, a.MIME, readerAt{ctx, f}, a.Blob.ByteSize, maxBytes)
		policy = "preserved-safe-svg-v1"
	}
	if e != nil {
		return OriginalValidation{}, e
	}
	if e = verifySourceBytes(ctx, f, ImportRequest{SHA256: a.Blob.SHA256, ByteSize: a.Blob.ByteSize, MaxBytes: maxBytes}); e != nil {
		return OriginalValidation{}, e
	}
	want := validationForPolicy(a, info, policy)
	if e = authorize(ctx, a); e != nil {
		return OriginalValidation{}, e
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return OriginalValidation{}, os.ErrClosed
	}
	db, e = s.stableDB(ctx)
	if e != nil {
		return OriginalValidation{}, e
	}
	actual, e := aliasFrom(ctx, db, owner, id)
	if e == nil && validationForPolicy(actual, info, policy) != want {
		e = invalid("核验期间原件别名变化")
	}
	var check *os.File
	if e == nil {
		check, e = s.openAliasBytes(ctx, db, actual)
	}
	if e == nil {
		after, x := f.Stat()
		other, y := check.Stat()
		if x != nil || y != nil || !os.SameFile(before, after) || !os.SameFile(after, other) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) || !sameChangeTime(before, after) {
			e = invalid("核验期间原件FD变化")
		}
	}
	if check != nil {
		e = errors.Join(e, check.Close())
	}
	e = errors.Join(e, db.Close())
	if e != nil {
		return OriginalValidation{}, e
	}
	if e = ctx.Err(); e != nil {
		return OriginalValidation{}, e
	}
	raw, _ := json.Marshal(want)
	if !s.uncertain.Load() {
		e = s.transaction(ctx, func(tx *sql.Tx) error {
			current, err := aliasFrom(ctx, tx, owner, id)
			if err != nil {
				return err
			}
			if validationForPolicy(current, info, policy) != want {
				return invalid("提交前别名变化")
			}
			old, err := originalValidation(ctx, tx, current)
			if err == nil {
				if old != want {
					return invalid("旧呈现证明冲突")
				}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			return writeOne(ctx, tx, `INSERT INTO custody_original_validations(owner,asset_id,binding,binding_sha256) VALUES(?,?,?,?)`, owner, id, raw, digest(raw))
		})
		if e == nil && s.afterCommit != nil {
			e = s.afterCommit()
		}
	}
	// A lost COMMIT is not a reason to overwrite or reclassify the archive.
	db, readErr := s.stableDB(ctx)
	if readErr != nil {
		return OriginalValidation{}, errors.Join(e, readErr)
	}
	got, readErr := originalValidation(ctx, db, a)
	readErr = errors.Join(readErr, db.Close())
	if readErr == nil && got == want {
		return got, e
	}
	return OriginalValidation{}, errors.Join(e, readErr)
}
