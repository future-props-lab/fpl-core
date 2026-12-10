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
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

const portableArchiveLimit int64 = 8 << 30

type SnapshotArchiveDescription struct {
	ArchiveDescription
	DisplayName string `json:"display_name"`
}

func (d SnapshotArchiveDescription) Fingerprint() (string, error) { return archiveHash(d) }

type GalgameArchiveManifest struct {
	ProjectID     string           `json:"project_id"`
	Files         []ArchiveFileKey `json:"files"`
	StoryOrdinals []int            `json:"story_ordinals"`
}

func (m GalgameArchiveManifest) Fingerprint() (string, error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	// Pydantic's typed manifest preserves declaration order and UTF-8.
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func (m GalgameArchiveManifest) validate() error {
	id, err := uuid.Parse(m.ProjectID)
	if err != nil || id.Version() != 4 || id.String() != m.ProjectID || m.Files == nil || m.StoryOrdinals == nil || len(m.Files) > 9998 || len(m.StoryOrdinals) > 9998 {
		return archiveConflict("invalid_archive_manifest")
	}
	for i, f := range m.Files {
		if f.Ordinal != i || !archiveDigest.MatchString(f.DescriptorSHA) {
			return archiveConflict("invalid_archive_manifest")
		}
	}
	previous := -1
	for _, i := range m.StoryOrdinals {
		if i <= previous || i < 0 || i >= len(m.Files) {
			return archiveConflict("invalid_archive_manifest")
		}
		previous = i
	}
	return nil
}

type galgameArchiveMetadata struct {
	archiveMetadata
	Project string `json:"galgame_project_id"`
}
type galgameArchiveSnapshot struct {
	Asset  galgameArchiveMetadata `json:"asset"`
	Result json.RawMessage        `json:"result"`
}
type galgameArchiveFile struct {
	Ordinal        int
	ID, Descriptor string
	Snapshot       galgameArchiveSnapshot
}

type GalgameArchiveView struct {
	State    string
	Manifest GalgameArchiveManifest
	Files    []Asset
}

// InspectGalgameArchive exposes a sealed exact receipt to the owning provider.
// It cannot expand an owner's scope or publish a staged original.
func (s *Store) InspectGalgameArchive(ctx context.Context, owner string, key ArchiveKey, digest string) (GalgameArchiveView, error) {
	var out GalgameArchiveView
	if err := validateArchive(owner, key); err != nil {
		return out, err
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, err := galgameArchiveLoad(ctx, tx, owner, key)
		if err != nil {
			return err
		}
		if !batch.Manifest.Valid || batch.Manifest.String != digest || batch.State != "sealed" && batch.State != "published" {
			return archiveConflict("archive_unsealed")
		}
		var projections []GalgameArchiveManifest
		if json.Unmarshal(batch.Projections, &projections) != nil || len(projections) != 1 {
			return archiveConflict("archive_projection_changed")
		}
		manifest := projections[0]
		fp, err := manifest.Fingerprint()
		if err != nil || fp != digest || manifest.ProjectID != galgameArchiveProject(key) {
			return archiveConflict("archive_projection_changed")
		}
		files, err := galgameArchiveFiles(ctx, tx, owner, key)
		if err != nil {
			return err
		}
		if len(files) != len(manifest.Files) {
			return archiveConflict("archive_files_incomplete")
		}
		out = GalgameArchiveView{State: batch.State, Manifest: manifest, Files: []Asset{}}
		for i, f := range files {
			if f.Ordinal != i || manifest.Files[i].DescriptorSHA != f.Descriptor {
				return archiveConflict("archive_files_incomplete")
			}
			out.Files = append(out.Files, f.asset(owner))
		}
		return nil
	})
	return out, err
}

func galgameArchiveProject(key ArchiveKey) string {
	id, _ := uuid.Parse(key.BatchID)
	return id.String()
}
func (f galgameArchiveFile) asset(owner string) Asset {
	a := f.Snapshot.Asset
	return Asset{ID: f.ID, OwnerID: owner, OriginalFilename: a.OriginalFilename, DisplayName: a.DisplayName, StorageKey: a.StorageKey, StorageVersion: a.StorageVersion, Kind: a.Kind, MIMEType: a.MIME, ByteSize: a.Bytes, GalgameProjectID: sql.NullString{String: a.Project, Valid: true}}
}
func galgameArchiveLoad(ctx context.Context, q rowQuery, owner string, key ArchiveKey) (archiveBatch, error) {
	var b archiveBatch
	var projections sql.NullString
	err := q.QueryRowContext(ctx, "SELECT source_sha256,state,manifest_sha256,projections FROM asset_galgame_archive_batches WHERE owner_user_id=? AND batch_id=?", owner, key.BatchID).Scan(&b.Source, &b.State, &b.Manifest, &projections)
	if err == nil && b.Source != key.SourceSHA {
		return b, archiveConflict("archive_source_conflict")
	}
	if projections.Valid {
		b.Projections = json.RawMessage(projections.String)
	}
	return b, err
}
func galgameArchiveFiles(ctx context.Context, tx *sql.Tx, owner string, key ArchiveKey) ([]galgameArchiveFile, error) {
	rows, err := tx.QueryContext(ctx, "SELECT ordinal,asset_id,descriptor_sha256,metadata_snapshot FROM asset_galgame_archive_files WHERE owner_user_id=? AND batch_id=? ORDER BY ordinal", owner, key.BatchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []galgameArchiveFile{}
	for rows.Next() {
		f, err := readGalgameArchiveFile(rows, key)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func readGalgameArchiveFile(row scanner, key ArchiveKey) (galgameArchiveFile, error) {
	var f galgameArchiveFile
	var raw string
	if err := row.Scan(&f.Ordinal, &f.ID, &f.Descriptor, &raw); err != nil {
		return f, err
	}
	if json.Unmarshal([]byte(raw), &f.Snapshot) != nil || f.Snapshot.Asset.Project != galgameArchiveProject(key) || !archiveDigest.MatchString(f.Descriptor) || validateArchiveSnapshot(f.ID, archiveSnapshot{Asset: f.Snapshot.Asset.archiveMetadata, Result: f.Snapshot.Result}) != nil {
		return f, archiveConflict("archive_snapshot_changed")
	}
	var scopes struct {
		Asset map[string]json.RawMessage `json:"asset"`
	}
	if json.Unmarshal([]byte(raw), &scopes) != nil {
		return f, archiveConflict("archive_snapshot_changed")
	}
	for _, name := range []string{"project_id", "video_editor_project_id", "motion_compositor_project_id"} {
		if value := scopes.Asset[name]; len(value) > 0 && string(value) != "null" {
			return f, archiveConflict("archive_scope_changed")
		}
	}
	return f, nil
}
func galgameArchiveFileAt(ctx context.Context, tx *sql.Tx, owner string, key ArchiveKey, ordinal int) (galgameArchiveFile, error) {
	return readGalgameArchiveFile(tx.QueryRowContext(ctx, "SELECT ordinal,asset_id,descriptor_sha256,metadata_snapshot FROM asset_galgame_archive_files WHERE owner_user_id=? AND batch_id=? AND ordinal=?", owner, key.BatchID, ordinal), key)
}

// StageGalgameArchive streams a verified private original. A stage receipt does
// not publish metadata. The provider must seal and record its own durable decision.
func (s *Store) StageGalgameArchive(ctx context.Context, owner string, key ArchiveKey, ordinal int, d SnapshotArchiveDescription, input *os.File, authorize func(context.Context) error) (result Asset, err error) {
	if err := validateArchive(owner, key); err != nil {
		return result, err
	}
	if ordinal < 0 || ordinal >= 9998 || input == nil || authorize == nil || d.Bytes < 1 || d.Bytes > portableArchiveLimit || !archiveDigest.MatchString(d.SHA) || !archiveMIME.MatchString(d.MIME) || d.Filename == "" || filepath.Base(d.Filename) != d.Filename || strings.ContainsAny(d.Filename, "\\/") || strings.ContainsFunc(d.Filename, func(r rune) bool { return r < 32 }) || utf8.RuneCountInString(d.Filename) > 255 || !utf8.ValidString(d.Filename) || !utf8.ValidString(d.DisplayName) || utf8.RuneCountInString(d.DisplayName) < 1 || utf8.RuneCountInString(d.DisplayName) > 255 {
		return result, fault.New(422, "invalid_archive_file", "归档素材描述无效")
	}
	if err := authorize(ctx); err != nil {
		return result, err
	}
	digest, err := d.Fingerprint()
	if err != nil {
		return result, err
	}
	// Read an existing immutable receipt before touching any new input bytes.
	prior := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, e := galgameArchiveLoad(ctx, tx, owner, key)
		if e == sql.ErrNoRows {
			return nil
		}
		if e != nil {
			return e
		}
		if batch.State == "aborted" {
			return archiveConflict("archive_aborted")
		}
		f, e := galgameArchiveFileAt(ctx, tx, owner, key, ordinal)
		if e == nil {
			if f.Descriptor != digest {
				return archiveConflict("archive_file_conflict")
			}
			result = f.asset(owner)
			prior = true
			return nil
		}
		if e != sql.ErrNoRows {
			return e
		}
		if batch.State != "staging" {
			return archiveConflict("archive_outcome_conflict")
		}
		return nil
	})
	if err != nil || prior {
		return result, err
	}
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != d.Bytes {
		return result, fault.New(422, "archive_file_changed", "归档文件摘要或长度不符")
	}
	project := galgameArchiveProject(key)
	directory, err := privateDirectories(s.root, "accounts", owner, "applications", "galgame-workshop", "projects", project, "assets")
	if err != nil {
		return result, err
	}
	file, err := os.CreateTemp(directory, "archive-")
	if err != nil {
		return result, err
	}
	defer file.Close()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(file.Name())
		}
	}()
	if err := file.Chmod(0600); err != nil {
		return result, err
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(file, hash), uploadReader{ctx, io.NewSectionReader(input, 0, d.Bytes)}, make([]byte, 128<<10))
	if err != nil {
		return result, err
	}
	if n != d.Bytes || hex.EncodeToString(hash.Sum(nil)) != d.SHA {
		return result, fault.New(422, "archive_file_changed", "归档文件摘要或长度不符")
	}
	media, err := mediafile.ValidateOriginalReader(ctx, d.Filename, d.MIME, file, d.Bytes, portableArchiveLimit)
	if err != nil {
		return result, err
	}
	if media.Filename != d.Filename || media.MIME != d.MIME {
		return result, fault.New(422, "archive_file_changed", "归档文件描述与原件不符")
	}
	if err := file.Sync(); err != nil {
		return result, err
	}
	directoryHandle, err := os.Open(directory)
	if err != nil {
		return result, err
	}
	syncError := directoryHandle.Sync()
	closeError := directoryHandle.Close()
	if syncError != nil {
		return result, syncError
	}
	if closeError != nil {
		return result, closeError
	}
	if err := authorize(ctx); err != nil {
		return result, err
	}
	result = Asset{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte("galgame-archive-asset\x00"+owner+"\x00"+key.BatchID+"\x00"+strconv.Itoa(ordinal))).String(), OwnerID: owner, OriginalFilename: d.Filename, DisplayName: d.DisplayName, StorageKey: filepath.Base(file.Name()), StorageVersion: 2, Kind: media.Kind, MIMEType: media.MIME, ByteSize: d.Bytes, GalgameProjectID: sql.NullString{String: project, Valid: true}}
	stored := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, e := galgameArchiveLoad(ctx, tx, owner, key)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if e == sql.ErrNoRows {
			if _, e = tx.ExecContext(ctx, "INSERT INTO asset_galgame_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'staging',?)", owner, key.BatchID, key.SourceSHA, refTime()); e != nil {
				return e
			}
		} else {
			if batch.State == "aborted" {
				return archiveConflict("archive_aborted")
			}
			f, e := galgameArchiveFileAt(ctx, tx, owner, key, ordinal)
			if e == nil {
				if f.Descriptor != digest {
					return archiveConflict("archive_file_conflict")
				}
				result = f.asset(owner)
				return nil
			}
			if e != sql.ErrNoRows {
				return e
			}
			if batch.State != "staging" {
				return archiveConflict("archive_outcome_conflict")
			}
		}
		var total int64
		if e := tx.QueryRowContext(ctx, "SELECT COALESCE(sum(json_extract(metadata_snapshot,'$.asset.byte_size')),0) FROM asset_galgame_archive_files WHERE owner_user_id=? AND batch_id=?", owner, key.BatchID).Scan(&total); e != nil {
			return e
		}
		if total > portableArchiveLimit-d.Bytes {
			return fault.New(413, "archive_media_too_large", "归档素材总量超限")
		}
		receipt, e := json.Marshal(map[string]any{"id": result.ID, "original_filename": result.OriginalFilename, "display_name": result.DisplayName, "mime_type": result.MIMEType, "media_kind": result.Kind, "byte_size": result.ByteSize, "revision": 0})
		if e != nil {
			return e
		}
		metadata := galgameArchiveSnapshot{Asset: galgameArchiveMetadata{archiveMetadata: archiveMetadata{result.OriginalFilename, result.DisplayName, result.StorageKey, 2, result.Kind, result.MIMEType, result.ByteSize}, Project: project}, Result: receipt}
		raw, e := json.Marshal(metadata)
		if e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "INSERT INTO asset_galgame_archive_files(owner_user_id,batch_id,ordinal,asset_id,descriptor_sha256,metadata_snapshot) VALUES(?,?,?,?,?,?)", owner, key.BatchID, ordinal, result.ID, digest, string(raw))
		stored = e == nil
		return e
	})
	var uncertain *sqlite.CommitError
	if err == nil && stored || errors.As(err, &uncertain) {
		keep = true
	}
	return result, err
}

func (s *Store) SealGalgameArchive(ctx context.Context, owner string, key ArchiveKey, manifest GalgameArchiveManifest) (string, error) {
	if err := validateArchive(owner, key); err != nil {
		return "", err
	}
	digest, err := manifest.Fingerprint()
	if err != nil {
		return "", err
	}
	if strings.ReplaceAll(manifest.ProjectID, "-", "") != key.BatchID {
		return "", archiveConflict("archive_project_mismatch")
	}
	state := ""
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, e := galgameArchiveLoad(ctx, tx, owner, key)
		if e == sql.ErrNoRows {
			if _, e = tx.ExecContext(ctx, "INSERT INTO asset_galgame_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'staging',?)", owner, key.BatchID, key.SourceSHA, refTime()); e != nil {
				return e
			}
			batch.State = "staging"
		} else if e != nil {
			return e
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
		if batch.State != "staging" {
			return archiveConflict("archive_outcome_conflict")
		}
		files, e := galgameArchiveFiles(ctx, tx, owner, key)
		if e != nil {
			return e
		}
		if len(files) != len(manifest.Files) {
			return archiveConflict("archive_files_incomplete")
		}
		for i, f := range files {
			if f.Ordinal != i || f.Descriptor != manifest.Files[i].DescriptorSHA {
				return archiveConflict("archive_files_incomplete")
			}
		}
		var existing int
		if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_sets WHERE service_id='galgame' AND resource_kind='story' AND resource_id=?", manifest.ProjectID).Scan(&existing); e != nil {
			return e
		}
		if existing != 0 {
			return archiveConflict("archive_project_overlap")
		}
		raw, e := json.Marshal([]GalgameArchiveManifest{manifest})
		if e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "UPDATE asset_galgame_archive_batches SET state='sealed',manifest_sha256=?,projections=? WHERE owner_user_id=? AND batch_id=?", digest, string(raw), owner, key.BatchID)
		state = "sealed"
		return e
	})
	return state, err
}

// SettleGalgameArchive publishes exactly a sealed provider decision. Unknown
// source outcomes stay staged; a restart alone never invents an abort.
func (s *Store) SettleGalgameArchive(ctx context.Context, owner string, key ArchiveKey, commit bool, digest string) (string, error) {
	if err := validateArchive(owner, key); err != nil {
		return "", err
	}
	target := "aborted"
	if commit {
		target = "published"
	}
	state := ""
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		batch, e := galgameArchiveLoad(ctx, tx, owner, key)
		if e == sql.ErrNoRows && !commit {
			_, e = tx.ExecContext(ctx, "INSERT INTO asset_galgame_archive_batches(owner_user_id,batch_id,source_sha256,state,created_at) VALUES(?,?,?,'aborted',?)", owner, key.BatchID, key.SourceSHA, refTime())
			state = target
			return e
		}
		if e != nil {
			return e
		}
		if commit && (!batch.Manifest.Valid || digest != batch.Manifest.String) {
			return archiveConflict("archive_manifest_conflict")
		}
		if batch.State == target {
			state = target
			return nil
		}
		if batch.State == "published" || batch.State == "aborted" || commit && batch.State != "sealed" {
			return archiveConflict("archive_outcome_conflict")
		}
		files, e := galgameArchiveFiles(ctx, tx, owner, key)
		if e != nil {
			return e
		}
		if commit {
			var projections []GalgameArchiveManifest
			if json.Unmarshal(batch.Projections, &projections) != nil || len(projections) != 1 {
				return archiveConflict("archive_projection_changed")
			}
			m := projections[0]
			fp, e := m.Fingerprint()
			if e != nil || fp != digest || m.ProjectID != galgameArchiveProject(key) || len(m.Files) != len(files) {
				return archiveConflict("archive_projection_changed")
			}
			for i, f := range files {
				if f.Ordinal != i || m.Files[i].DescriptorSHA != f.Descriptor {
					return archiveConflict("archive_projection_changed")
				}
			}
			set := uuid.NewString()
			if _, e := tx.ExecContext(ctx, "INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,updated_at,deleted) VALUES(?,?,'galgame','story',?,0,0,?,0)", set, owner, m.ProjectID, refTime()); e != nil {
				return e
			}
			for i, f := range files {
				a := f.asset(owner)
				original, e := s.path(a)
				if e != nil {
					return e
				}
				info, e := os.Lstat(original)
				if e != nil || !info.Mode().IsRegular() || info.Size() != a.ByteSize {
					return fault.New(422, "asset_integrity", "归档原件不可用")
				}
				// A same-size change after staging must not become a published
				// original. Reconstruct the signed descriptor from the owned FD.
				file, _, e := s.openOriginal(original, info, a)
				if e != nil {
					return e
				}
				hash := sha256.New()
				n, copyError := io.CopyBuffer(hash, uploadReader{ctx, file}, make([]byte, 128<<10))
				closeError := file.Close()
				if copyError != nil {
					return copyError
				}
				if closeError != nil {
					return closeError
				}
				description := SnapshotArchiveDescription{ArchiveDescription: ArchiveDescription{Filename: a.OriginalFilename, MIME: a.MIMEType, Bytes: n, SHA: hex.EncodeToString(hash.Sum(nil))}, DisplayName: a.DisplayName}
				proof, e := description.Fingerprint()
				if e != nil || n != a.ByteSize || proof != f.Descriptor {
					return archiveConflict("archive_file_changed")
				}
				stamp := refTime()
				if _, e := tx.ExecContext(ctx, "INSERT INTO visual_assets(id,owner_user_id,galgame_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,0,?,?)", a.ID, owner, m.ProjectID, a.OriginalFilename, a.DisplayName, a.StorageKey, a.StorageVersion, a.Kind, a.MIMEType, a.ByteSize, stamp, stamp); e != nil {
					return e
				}
				if slices.Contains(m.StoryOrdinals, i) {
					if _, e := tx.ExecContext(ctx, "INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES(?,?,?)", set, a.ID, owner); e != nil {
						return e
					}
				}
			}
		} else {
			for _, f := range files {
				if e := scheduleDeletion(ctx, tx, f.asset(owner)); e != nil {
					return e
				}
			}
		}
		_, e = tx.ExecContext(ctx, "UPDATE asset_galgame_archive_batches SET state=? WHERE owner_user_id=? AND batch_id=?", target, owner, key.BatchID)
		state = target
		return e
	})
	return state, err
}
