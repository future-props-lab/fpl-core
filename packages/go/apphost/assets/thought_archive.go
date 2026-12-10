package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type ThoughtArchiveDescription struct {
	Kind     string `json:"kind"`
	Filename string `json:"filename"`
	MIME     string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
	SHA      string `json:"content_sha256"`
}
type ThoughtArchiveProjection struct {
	Kind     string   `json:"resource_kind"`
	ID       string   `json:"resource_id"`
	Revision int64    `json:"resource_revision"`
	Assets   []string `json:"asset_ids"`
}
type ThoughtArchiveManifest struct {
	Files       []ArchiveFileKey           `json:"files"`
	Projections []ThoughtArchiveProjection `json:"projections"`
}

func (d ThoughtArchiveDescription) Fingerprint() (string, error) { return archiveHash(d) }
func (m ThoughtArchiveManifest) Fingerprint() (string, error) {
	value, err := m.canonical()
	if err != nil {
		return "", err
	}
	return archiveHash(value)
}
func (m ThoughtArchiveManifest) canonical() (ThoughtArchiveManifest, error) {
	if len(m.Files) > 10000 || len(m.Projections) > 30000 {
		return m, fault.New(422, "invalid_archive_manifest", "归档清单无效")
	}
	m.Files = slices.Clone(m.Files)
	if m.Files == nil {
		m.Files = []ArchiveFileKey{}
	}
	m.Projections = slices.Clone(m.Projections)
	if m.Projections == nil {
		m.Projections = []ThoughtArchiveProjection{}
	}
	for i, file := range m.Files {
		if file.Ordinal != i || !archiveDigest.MatchString(file.DescriptorSHA) {
			return m, fault.New(422, "invalid_archive_manifest", "归档文件序号或摘要无效")
		}
	}
	previous := ""
	for i := range m.Projections {
		ref := &m.Projections[i]
		id, err := uuid.Parse(ref.ID)
		key := ref.Kind + "\x00" + ref.ID
		if !slices.Contains([]string{"knowledge-base", "note", "template"}, ref.Kind) || err != nil || id.String() != ref.ID || ref.Revision < 0 || len(ref.Assets) > 10000 || (i > 0 && key <= previous) {
			return m, fault.New(422, "invalid_archive_manifest", "归档资源归属或排序无效")
		}
		previous = key
		ref.Assets = slices.Clone(ref.Assets)
		if ref.Assets == nil {
			ref.Assets = []string{}
		}
		slices.Sort(ref.Assets)
		for j, asset := range ref.Assets {
			if !referenceID.MatchString(asset) || (j > 0 && asset == ref.Assets[j-1]) {
				return m, fault.New(422, "invalid_archive_manifest", "归档素材标识无效或重复")
			}
		}
	}
	return m, nil
}
func thoughtArchiveLoad(ctx context.Context, tx *sql.Tx, owner string, key ArchiveKey) (archiveBatch, error) {
	var b archiveBatch
	var projections sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT source_sha256,state,manifest_sha256,projections FROM asset_thought_archive_batches WHERE owner_user_id=? AND batch_id=?", owner, key.BatchID).Scan(&b.Source, &b.State, &b.Manifest, &projections)
	if err == nil && b.Source != key.SourceSHA {
		return b, archiveConflict("archive_source_conflict")
	}
	if projections.Valid {
		b.Projections = json.RawMessage(projections.String)
	}
	return b, err
}

// StageThoughtArchive retains an original privately until Thought supplies its
// durable outcome. It uses the existing app-owned tables, including old batch
// receipts, and never infers an abort from a timeout or an absent response.
func (s *Store) StageThoughtArchive(ctx context.Context, owner string, key ArchiveKey, ordinal int, d ThoughtArchiveDescription, content []byte) (result Asset, err error) {
	if err := validateArchive(owner, key); err != nil {
		return result, err
	}
	validName := d.Filename != "" && utf8.RuneCountInString(d.Filename) <= 255 && filepath.Base(d.Filename) == d.Filename && !strings.Contains(d.Filename, `\`)
	for _, r := range d.Filename {
		if r < 32 {
			validName = false
		}
	}
	if !validName || ordinal < 0 || ordinal >= 10000 || !slices.Contains([]string{"image", "attachment"}, d.Kind) || !archiveMIME.MatchString(d.MIME) || d.Bytes < 1 || d.Bytes > 200<<20 || d.Bytes != int64(len(content)) || !archiveDigest.MatchString(d.SHA) {
		return result, fault.New(422, "invalid_archive_file", "归档素材描述无效")
	}
	sum := sha256.Sum256(content)
	if d.SHA != hex.EncodeToString(sum[:]) {
		return result, fault.New(422, "archive_file_changed", "归档文件摘要或长度不符")
	}
	extension := strings.ToLower(filepath.Ext(d.Filename))
	if !slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".avif", ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".csv", ".json", ".zip"}, extension) {
		return result, fault.New(422, "unsupported_file_type", "思绪归档不支持此附件类型")
	}
	info, data, err := mediafile.Validate(d.Filename, d.MIME, content, 200<<20)
	if err != nil {
		return result, err
	}
	digest, err := d.Fingerprint()
	if err != nil {
		return result, err
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-archive-asset\x00"+owner+"\x00"+key.BatchID+"\x00"+strconv.Itoa(ordinal))).String()
	blob := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-archive-blob\x00"+id)).String()
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := thoughtArchiveLoad(ctx, tx, owner, key)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			if batch.State == "aborted" {
				return archiveConflict("archive_aborted")
			}
			var priorID, previous, raw string
			found := tx.QueryRowContext(ctx, "SELECT asset_id,descriptor_sha256,metadata_snapshot FROM asset_thought_archive_files WHERE owner_user_id=? AND batch_id=? AND ordinal=?", owner, key.BatchID, ordinal).Scan(&priorID, &previous, &raw)
			if found == nil {
				if previous != digest {
					return archiveConflict("archive_file_conflict")
				}
				var snapshot archiveSnapshot
				if json.Unmarshal([]byte(raw), &snapshot) != nil {
					return archiveConflict("archive_snapshot_changed")
				}
				if err := validateArchiveSnapshot(priorID, snapshot); err != nil {
					return err
				}
				result = archiveAsset(owner, archiveFile{ID: priorID, Snapshot: snapshot})
				return nil
			}
			if found != sql.ErrNoRows {
				return found
			}
			if batch.State != "staging" {
				return archiveConflict("archive_conflict")
			}
		} else {
			if _, err := tx.ExecContext(ctx, "INSERT INTO asset_thought_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'staging',?)", owner, key.BatchID, key.SourceSHA, refTime()); err != nil {
				return err
			}
		}
		var total int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(json_extract(metadata_snapshot,'$.asset.byte_size')),0) FROM asset_thought_archive_files WHERE owner_user_id=? AND batch_id=?`, owner, key.BatchID).Scan(&total); err != nil {
			return err
		}
		if total < 0 || int64(len(data)) > 8<<30-total {
			return fault.New(413, "archive_media_too_large", "归档素材总量超限")
		}
		directory, err := privateDirectories(s.root, "accounts", owner, "library", "assets")
		if err != nil {
			return err
		}
		if err := publishFile(filepath.Join(directory, blob), data); err != nil {
			return err
		}
		result = Asset{ID: id, OwnerID: owner, OriginalFilename: info.Filename, DisplayName: displayName(info.Filename, info.Filename), StorageKey: blob, StorageVersion: 2, Kind: info.Kind, MIMEType: info.MIME, ByteSize: int64(len(data))}
		receipt, err := json.Marshal(map[string]any{"id": id, "original_filename": info.Filename, "mime_type": info.MIME, "media_kind": info.Kind, "byte_size": len(data), "revision": 0})
		if err != nil {
			return err
		}
		snapshot := archiveSnapshot{Asset: archiveMetadata{info.Filename, result.DisplayName, blob, 2, info.Kind, info.MIME, int64(len(data))}, Result: receipt}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO asset_thought_archive_files(owner_user_id,batch_id,ordinal,asset_id,descriptor_sha256,metadata_snapshot) VALUES(?,?,?,?,?,?)", owner, key.BatchID, ordinal, id, digest, string(raw))
		return err
	})
	return result, err
}

func checkThoughtProjections(ctx context.Context, tx *sql.Tx, projections []ThoughtArchiveProjection) error {
	for _, ref := range projections {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_sets WHERE service_id='thought' AND resource_kind=? AND resource_id=?", ref.Kind, ref.ID).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return archiveConflict("archive_projection_exists")
		}
	}
	return nil
}
func (s *Store) SealThoughtArchive(ctx context.Context, owner string, key ArchiveKey, manifest ThoughtArchiveManifest) (state string, err error) {
	if err := validateArchive(owner, key); err != nil {
		return "", err
	}
	manifest, err = manifest.canonical()
	if err != nil {
		return "", err
	}
	digest, err := manifest.Fingerprint()
	if err != nil {
		return "", err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := thoughtArchiveLoad(ctx, tx, owner, key)
		if err == sql.ErrNoRows {
			_, err = tx.ExecContext(ctx, "INSERT INTO asset_thought_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'staging',?)", owner, key.BatchID, key.SourceSHA, refTime())
			batch = archiveBatch{State: "staging"}
		}
		if err != nil {
			return err
		}
		if batch.State == "aborted" {
			return archiveConflict("archive_aborted")
		}
		if batch.Manifest.Valid {
			if batch.Manifest.String != digest {
				return archiveConflict("archive_manifest_conflict")
			}
			state = batch.State
			return nil
		}
		staged, err := archiveFilesFrom(ctx, tx, "asset_thought_archive_files", owner, key)
		if err != nil {
			return err
		}
		if len(staged) != len(manifest.Files) {
			return archiveConflict("archive_files_incomplete")
		}
		ids := map[string]bool{}
		for i, file := range staged {
			if file.Ordinal != i || file.Descriptor != manifest.Files[i].DescriptorSHA {
				return archiveConflict("archive_files_incomplete")
			}
			ids[file.ID] = true
		}
		for _, ref := range manifest.Projections {
			for _, id := range ref.Assets {
				if !ids[id] {
					return archiveConflict("archive_reference_mismatch")
				}
			}
		}
		if err := checkThoughtProjections(ctx, tx, manifest.Projections); err != nil {
			return err
		}
		raw, err := json.Marshal(manifest.Projections)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE asset_thought_archive_batches SET state='sealed',manifest_sha256=?,projections=? WHERE owner_user_id=? AND batch_id=?", digest, string(raw), owner, key.BatchID)
		state = "sealed"
		return err
	})
	return state, err
}

func (s *Store) SettleThoughtArchive(ctx context.Context, owner string, key ArchiveKey, commit bool, digest string) (state string, err error) {
	if err := validateArchive(owner, key); err != nil {
		return "", err
	}
	target := "aborted"
	if commit {
		target = "published"
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := thoughtArchiveLoad(ctx, tx, owner, key)
		if err == sql.ErrNoRows && !commit {
			_, err = tx.ExecContext(ctx, "INSERT INTO asset_thought_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'aborted',?)", owner, key.BatchID, key.SourceSHA, refTime())
			state = target
			return err
		}
		if err != nil {
			return err
		}
		if commit && (!batch.Manifest.Valid || batch.Manifest.String != digest) {
			return archiveConflict("archive_manifest_conflict")
		}
		if batch.State == target {
			state = target
			return nil
		}
		if batch.State == "aborted" || batch.State == "published" || (commit && batch.State != "sealed") {
			return archiveConflict("archive_outcome_conflict")
		}
		staged, err := archiveFilesFrom(ctx, tx, "asset_thought_archive_files", owner, key)
		if err != nil {
			return err
		}
		if commit {
			manifest := ThoughtArchiveManifest{Files: []ArchiveFileKey{}, Projections: []ThoughtArchiveProjection{}}
			if json.Unmarshal(batch.Projections, &manifest.Projections) != nil {
				return archiveConflict("archive_projection_changed")
			}
			for _, file := range staged {
				manifest.Files = append(manifest.Files, ArchiveFileKey{Ordinal: file.Ordinal, DescriptorSHA: file.Descriptor})
			}
			canonical, err := manifest.canonical()
			if err != nil {
				return archiveConflict("archive_projection_changed")
			}
			manifest = canonical
			hash, err := manifest.Fingerprint()
			if err != nil || hash != digest {
				return archiveConflict("archive_projection_changed")
			}
			if err := checkThoughtProjections(ctx, tx, manifest.Projections); err != nil {
				return err
			}
			ids := map[string]bool{}
			for _, file := range staged {
				a := archiveAsset(owner, file)
				original, err := s.path(a)
				if err != nil {
					return fault.New(422, "asset_integrity", "归档原件不可用")
				}
				info, err := os.Lstat(original)
				if err != nil || !info.Mode().IsRegular() || info.Size() != a.ByteSize {
					return fault.New(422, "asset_integrity", "归档原件不可用或大小不匹配")
				}
				stamp := refTime()
				if _, err := tx.ExecContext(ctx, "INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,0,?,?)", a.ID, owner, a.OriginalFilename, a.DisplayName, a.StorageKey, a.StorageVersion, a.Kind, a.MIMEType, a.ByteSize, stamp, stamp); err != nil {
					return err
				}
				ids[a.ID] = true
			}
			for _, ref := range manifest.Projections {
				set := uuid.NewString()
				if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,updated_at,deleted) VALUES(?,?,'thought',?,?,?,0,?,0)", set, owner, ref.Kind, ref.ID, ref.Revision, refTime()); err != nil {
					return err
				}
				for _, id := range ref.Assets {
					if !ids[id] {
						return archiveConflict("archive_reference_mismatch")
					}
					if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES(?,?,?)", set, id, owner); err != nil {
						return err
					}
				}
			}
		} else {
			for _, file := range staged {
				if err := scheduleDeletion(ctx, tx, archiveAsset(owner, file)); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE asset_thought_archive_batches SET state=? WHERE owner_user_id=? AND batch_id=?", target, owner, key.BatchID)
		state = target
		return err
	})
	return state, err
}
