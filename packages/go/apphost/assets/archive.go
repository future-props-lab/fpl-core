package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type ArchiveKey struct {
	BatchID   string `json:"batch_id"`
	SourceSHA string `json:"source_sha256"`
}
type ArchiveFileKey struct {
	Ordinal       int    `json:"ordinal"`
	DescriptorSHA string `json:"descriptor_sha256"`
}
type PresentationManifest struct {
	ProjectID string           `json:"project_id"`
	Files     []ArchiveFileKey `json:"files"`
	Assets    []string         `json:"asset_ids"`
}
type ArchiveDescription struct {
	Filename string `json:"filename"`
	MIME     string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
	SHA      string `json:"content_sha256"`
}
type archiveMetadata struct {
	OriginalFilename string `json:"original_filename"`
	DisplayName      string `json:"display_name"`
	StorageKey       string `json:"storage_key"`
	StorageVersion   int64  `json:"storage_version"`
	Kind             string `json:"media_kind"`
	MIME             string `json:"mime_type"`
	Bytes            int64  `json:"byte_size"`
}
type archiveSnapshot struct {
	Asset  archiveMetadata `json:"asset"`
	Result json.RawMessage `json:"result"`
}
type archiveFile struct {
	Ordinal        int
	ID, Descriptor string
	Snapshot       archiveSnapshot
}
type archiveBatch struct {
	Source, State string
	Manifest      sql.NullString
	Projections   json.RawMessage
}

var archiveBatchID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var archiveDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var archiveMIME = regexp.MustCompile(`^[a-z0-9.+-]+/[a-z0-9.+-]+$`)

func archiveConflict(code string) error {
	return fault.New(409, code, "归档批次状态或摘要不一致")
}
func validateArchive(owner string, key ArchiveKey) error {
	if !segment(owner) || !archiveBatchID.MatchString(key.BatchID) || !archiveDigest.MatchString(key.SourceSHA) {
		return fault.New(422, "invalid_archive", "归档范围或摘要无效")
	}
	return nil
}
func archiveHash(value any) (string, error) {
	raw, err := jsonio.PythonJSONASCIICompact(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func (d ArchiveDescription) Fingerprint() (string, error) { return archiveHash(d) }
func (m PresentationManifest) Fingerprint() (string, error) {
	m.Assets = slices.Clone(m.Assets)
	slices.Sort(m.Assets)
	return archiveHash(m)
}
func archiveLoad(ctx context.Context, q rowQuery, owner string, key ArchiveKey) (archiveBatch, error) {
	var b archiveBatch
	var projections sql.NullString
	err := q.QueryRowContext(ctx, "SELECT source_sha256,state,manifest_sha256,projections FROM asset_presentation_archive_batches WHERE owner_user_id=? AND batch_id=?", owner, key.BatchID).Scan(&b.Source, &b.State, &b.Manifest, &projections)
	if err == nil && b.Source != key.SourceSHA {
		return b, archiveConflict("archive_conflict")
	}
	if projections.Valid {
		b.Projections = json.RawMessage(projections.String)
	}
	return b, err
}
func archiveFiles(ctx context.Context, tx *sql.Tx, owner string, key ArchiveKey) ([]archiveFile, error) {
	return archiveFilesFrom(ctx, tx, "asset_presentation_archive_files", owner, key)
}
func archiveFilesFrom(ctx context.Context, tx *sql.Tx, table, owner string, key ArchiveKey) ([]archiveFile, error) {
	if table != "asset_presentation_archive_files" && table != "asset_thought_archive_files" {
		return nil, archiveConflict("archive_scope_invalid")
	}
	rows, err := tx.QueryContext(ctx, "SELECT ordinal,asset_id,descriptor_sha256,metadata_snapshot FROM "+table+" WHERE owner_user_id=? AND batch_id=? ORDER BY ordinal", owner, key.BatchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []archiveFile{}
	for rows.Next() {
		var f archiveFile
		var raw string
		if err := rows.Scan(&f.Ordinal, &f.ID, &f.Descriptor, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &f.Snapshot); err != nil {
			return nil, err
		}
		if err := validateArchiveSnapshot(f.ID, f.Snapshot); err != nil {
			return nil, err
		}
		result = append(result, f)
	}
	return result, rows.Err()
}

func validateArchiveSnapshot(id string, snapshot archiveSnapshot) error {
	var result struct {
		ID       string `json:"id"`
		Filename string `json:"original_filename"`
		MIME     string `json:"mime_type"`
		Kind     string `json:"media_kind"`
		Bytes    int64  `json:"byte_size"`
		Revision int64  `json:"revision"`
	}
	if json.Unmarshal(snapshot.Result, &result) != nil || id == "" || result.ID != id || result.Filename != snapshot.Asset.OriginalFilename || result.MIME != snapshot.Asset.MIME || result.Kind != snapshot.Asset.Kind || result.Bytes != snapshot.Asset.Bytes || result.Bytes < 1 || result.Revision != 0 {
		return archiveConflict("archive_snapshot_changed")
	}
	return nil
}
func archiveAsset(owner string, f archiveFile) Asset {
	a := f.Snapshot.Asset
	return Asset{ID: f.ID, OwnerID: owner, OriginalFilename: a.OriginalFilename, DisplayName: a.DisplayName, StorageKey: a.StorageKey, StorageVersion: a.StorageVersion, Kind: a.Kind, MIMEType: a.MIME, ByteSize: a.Bytes}
}

// StagePresentationArchive keeps originals private: neither Describe nor the
// library list can observe metadata until the source's durable commit settles.
// No staged file expires on a timer, and uncertain COMMIT never removes it.
func (s *Store) StagePresentationArchive(ctx context.Context, owner string, key ArchiveKey, ordinal int, description ArchiveDescription, content []byte) (result Asset, err error) {
	if err := validateArchive(owner, key); err != nil {
		return result, err
	}
	validName := description.Filename != "" && utf8.RuneCountInString(description.Filename) <= 255 && filepath.Base(description.Filename) == description.Filename && !strings.Contains(description.Filename, `\`)
	for _, r := range description.Filename {
		if r < 32 {
			validName = false
		}
	}
	if ordinal < 0 || ordinal >= 5000 || description.Bytes != int64(len(content)) || description.Bytes < 1 || !archiveDigest.MatchString(description.SHA) || !validName || !archiveMIME.MatchString(description.MIME) {
		return result, fault.New(422, "invalid_archive_file", "归档素材描述无效")
	}
	sum := sha256.Sum256(content)
	if description.SHA != hex.EncodeToString(sum[:]) {
		return result, fault.New(422, "archive_file_changed", "归档文件摘要或长度不符")
	}
	info, data, err := mediafile.Validate(description.Filename, description.MIME, content, 100<<20)
	if err != nil {
		return result, err
	}
	if !slices.Contains([]string{"image", "audio", "video"}, info.Kind) {
		return result, fault.New(422, "archive_media_required", "文稿归档只支持图片、音频与视频")
	}
	// The descriptor binds the incoming bytes. SVG normalization may change the
	// stored byte count without changing this immutable request fingerprint.
	digest, err := description.Fingerprint()
	if err != nil {
		return result, err
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("presentation-archive-asset\x00"+owner+"\x00"+key.BatchID+"\x00"+strconv.Itoa(ordinal))).String()
	blob := uuid.NewSHA1(uuid.NameSpaceURL, []byte("presentation-archive-blob\x00"+id)).String()
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := archiveLoad(ctx, tx, owner, key)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			if batch.State == "aborted" {
				return archiveConflict("archive_aborted")
			}
			var priorID, previous, raw string
			found := tx.QueryRowContext(ctx, "SELECT asset_id,descriptor_sha256,metadata_snapshot FROM asset_presentation_archive_files WHERE owner_user_id=? AND batch_id=? AND ordinal=?", owner, key.BatchID, ordinal).Scan(&priorID, &previous, &raw)
			if found == nil {
				if previous != digest {
					return archiveConflict("archive_file_conflict")
				}
				var f archiveSnapshot
				if err := json.Unmarshal([]byte(raw), &f); err != nil {
					return err
				}
				if err := validateArchiveSnapshot(priorID, f); err != nil {
					return err
				}
				result = archiveAsset(owner, archiveFile{ID: priorID, Snapshot: f})
				return nil
			}
			if found != sql.ErrNoRows {
				return found
			}
			if batch.State != "staging" {
				return archiveConflict("archive_conflict")
			}
		} else {
			if _, err := tx.ExecContext(ctx, "INSERT INTO asset_presentation_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'staging',?)", owner, key.BatchID, key.SourceSHA, refTime()); err != nil {
				return err
			}
		}
		var total int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(json_extract(metadata_snapshot,'$.asset.byte_size')),0) FROM asset_presentation_archive_files WHERE owner_user_id=? AND batch_id=?`, owner, key.BatchID).Scan(&total); err != nil {
			return err
		}
		if total+int64(len(data)) > 100<<20 {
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
		_, err = tx.ExecContext(ctx, "INSERT INTO asset_presentation_archive_files(owner_user_id,batch_id,ordinal,asset_id,descriptor_sha256,metadata_snapshot) VALUES(?,?,?,?,?,?)", owner, key.BatchID, ordinal, id, digest, string(raw))
		return err
	})
	return result, err
}

func (s *Store) SealPresentationArchive(ctx context.Context, owner string, key ArchiveKey, manifest PresentationManifest) (string, error) {
	if err := validateArchive(owner, key); err != nil {
		return "", err
	}
	project, err := uuid.Parse(manifest.ProjectID)
	if err != nil || project.Version() != 4 || len(manifest.Files) < 1 || len(manifest.Files) > 5000 || len(manifest.Assets) < 1 || len(manifest.Assets) > 10000 {
		return "", fault.New(422, "invalid_archive_manifest", "归档清单无效")
	}
	manifest.Assets = slices.Clone(manifest.Assets)
	slices.Sort(manifest.Assets)
	for i, id := range manifest.Assets {
		if !referenceID.MatchString(id) || (i > 0 && id == manifest.Assets[i-1]) {
			return "", fault.New(422, "invalid_archive_manifest", "素材清单无效")
		}
	}
	for i, file := range manifest.Files {
		if file.Ordinal != i || !archiveDigest.MatchString(file.DescriptorSHA) {
			return "", fault.New(422, "invalid_archive_manifest", "归档文件序号或摘要无效")
		}
	}
	digest, err := manifest.Fingerprint()
	if err != nil {
		return "", err
	}
	state := ""
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := archiveLoad(ctx, tx, owner, key)
		if err != nil {
			return err
		}
		if batch.State == "aborted" {
			return archiveConflict("archive_unavailable")
		}
		if batch.Manifest.Valid {
			if batch.Manifest.String != digest {
				return archiveConflict("archive_manifest_conflict")
			}
			state = batch.State
			return nil
		}
		staged, err := archiveFiles(ctx, tx, owner, key)
		if err != nil {
			return err
		}
		if len(staged) != len(manifest.Files) {
			return archiveConflict("archive_files_incomplete")
		}
		stagedIDs := map[string]bool{}
		for i, file := range staged {
			if file.Ordinal != i || file.Descriptor != manifest.Files[i].DescriptorSHA {
				return archiveConflict("archive_files_incomplete")
			}
			if !slices.Contains(manifest.Assets, file.ID) {
				return archiveConflict("archive_reference_mismatch")
			}
			stagedIDs[file.ID] = true
		}
		var existing int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_sets WHERE service_id='presentation' AND resource_kind='project' AND resource_id=?", manifest.ProjectID).Scan(&existing); err != nil {
			return err
		}
		if existing != 0 {
			return archiveConflict("archive_reference_mismatch")
		}
		pins := []string{}
		for _, id := range manifest.Assets {
			if stagedIDs[id] {
				continue
			}
			a, err := describe(ctx, tx, owner, id)
			if err != nil {
				return err
			}
			if !isLibrary(a) || !slices.Contains([]string{"image", "audio", "video"}, a.Kind) {
				return archiveConflict("archive_reference_mismatch")
			}
			pins = append(pins, id)
		}
		set := uuid.NewString()
		if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,updated_at,deleted) VALUES(?,?,'presentation','project',?,-1,0,?,0)", set, owner, manifest.ProjectID, refTime()); err != nil {
			return err
		}
		for _, id := range pins {
			if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES(?,?,?)", set, id, owner); err != nil {
				return err
			}
		}
		projections, err := json.Marshal([]PresentationManifest{manifest})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE asset_presentation_archive_batches SET state='sealed',manifest_sha256=?,projections=? WHERE owner_user_id=? AND batch_id=?", digest, string(projections), owner, key.BatchID)
		state = "sealed"
		return err
	})
	return state, err
}

// SettlePresentationArchive accepts only a caller-owned durable source outcome.
// The application coordinates this with its journal; no network retry or model
// execution is performed here. Old sealed batches retain their original digest.
func (s *Store) SettlePresentationArchive(ctx context.Context, owner string, key ArchiveKey, commit bool, digest string) (string, error) {
	if err := validateArchive(owner, key); err != nil {
		return "", err
	}
	target := "aborted"
	if commit {
		target = "published"
	}
	state := ""
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := archiveLoad(ctx, tx, owner, key)
		if err == sql.ErrNoRows && !commit {
			_, err = tx.ExecContext(ctx, "INSERT INTO asset_presentation_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'aborted',?)", owner, key.BatchID, key.SourceSHA, refTime())
			state = target
			return err
		}
		if err != nil {
			return err
		}
		if commit && (!batch.Manifest.Valid || digest != batch.Manifest.String) {
			return archiveConflict("archive_manifest_conflict")
		}
		if batch.State == target {
			state = target
			return nil
		}
		if batch.State == "published" || batch.State == "aborted" || (commit && batch.State != "sealed") {
			return archiveConflict("archive_outcome_conflict")
		}
		var manifest PresentationManifest
		set := ""
		if batch.State == "sealed" {
			var projections []PresentationManifest
			if json.Unmarshal(batch.Projections, &projections) != nil || len(projections) != 1 {
				return archiveConflict("archive_projection_changed")
			}
			manifest = projections[0]
			var revision int64
			if err := tx.QueryRowContext(ctx, "SELECT id,resource_revision FROM asset_reference_sets WHERE owner_user_id=? AND service_id='presentation' AND resource_kind='project' AND resource_id=?", owner, manifest.ProjectID).Scan(&set, &revision); err != nil {
				return err
			}
			if revision != -1 {
				return archiveConflict("archive_projection_changed")
			}
		}
		staged, err := archiveFiles(ctx, tx, owner, key)
		if err != nil {
			return err
		}
		if commit {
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
				if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES(?,?,?)", set, a.ID, owner); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE asset_reference_sets SET resource_revision=0,updated_at=? WHERE id=? AND resource_revision=-1", refTime(), set); err != nil {
				return err
			}
		} else {
			if set != "" {
				if _, err := tx.ExecContext(ctx, "DELETE FROM asset_reference_sets WHERE id=? AND resource_revision=-1", set); err != nil {
					return err
				}
			}
			for _, file := range staged {
				if err := scheduleDeletion(ctx, tx, archiveAsset(owner, file)); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE asset_presentation_archive_batches SET state=? WHERE owner_user_id=? AND batch_id=?", target, owner, key.BatchID)
		state = target
		return err
	})
	return state, err
}
