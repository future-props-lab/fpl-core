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
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type VisualSegmentOriginal struct {
	Asset File   `json:"asset"`
	SHA   string `json:"sha256"`
}
type VisualSegmentBatch struct {
	State  string                  `json:"state"`
	Labels []string                `json:"labels"`
	Items  []VisualSegmentOriginal `json:"items"`
}

func visualSegmentKey(scope protocol.SegmentHandoff) ArchiveKey {
	return ArchiveKey{BatchID: strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl:video:segment:"+scope.Task)).String(), "-", ""), SourceSHA: scope.ManifestSHA}
}

func segmentScope(scope protocol.SegmentHandoff, manifest protocol.SegmentManifest) error {
	if e := scope.Validate(); e != nil {
		return e
	}
	d, e := manifest.Digest()
	if e != nil {
		return e
	}
	if d != scope.ManifestSHA || manifest.Target == nil {
		return archiveConflict("segment_handoff_conflict")
	}
	a, _ := json.Marshal(scope.Target)
	b, _ := json.Marshal(manifest.Target)
	if string(a) != string(b) {
		return archiveConflict("segment_handoff_conflict")
	}
	return nil
}
func visualSegmentRead(ctx context.Context, q rowQuery, owner string, scope protocol.SegmentHandoff) (string, protocol.SegmentManifest, error) {
	var source, raw, manifest, state string
	key := visualSegmentKey(scope)
	e := q.QueryRowContext(ctx, `SELECT source_sha256,CAST(scope AS TEXT),CAST(manifest AS TEXT),state FROM asset_video_segment_handoff_batches WHERE owner_user_id=? AND batch_id=?`, owner, key.BatchID).Scan(&source, &raw, &manifest, &state)
	if e != nil {
		return "", protocol.SegmentManifest{}, e
	}
	parsed, e := protocol.DecodeSegmentHandoff([]byte(raw))
	if e != nil {
		return "", protocol.SegmentManifest{}, e
	}
	a, e := parsed.Digest()
	if e != nil {
		return "", protocol.SegmentManifest{}, e
	}
	b, e := scope.Digest()
	if e != nil {
		return "", protocol.SegmentManifest{}, e
	}
	var m protocol.SegmentManifest
	if a != b || source != scope.ManifestSHA || json.Unmarshal([]byte(manifest), &m) != nil {
		return "", m, archiveConflict("segment_handoff_conflict")
	}
	return state, m, segmentScope(scope, m)
}
func visualSegmentFiles(ctx context.Context, tx *sql.Tx, owner string, scope protocol.SegmentHandoff) ([]archiveFile, error) {
	rows, e := tx.QueryContext(ctx, `SELECT ordinal,asset_id,descriptor_sha256,CAST(metadata_snapshot AS TEXT) FROM asset_video_segment_handoff_files WHERE owner_user_id=? AND batch_id=? ORDER BY ordinal`, owner, visualSegmentKey(scope).BatchID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []archiveFile{}
	for rows.Next() {
		var f archiveFile
		var raw string
		if e = rows.Scan(&f.Ordinal, &f.ID, &f.Descriptor, &raw); e != nil {
			return nil, e
		}
		if json.Unmarshal([]byte(raw), &f.Snapshot) != nil {
			return nil, archiveConflict("segment_snapshot_invalid")
		}
		if e = validateArchiveSnapshot(f.ID, f.Snapshot); e != nil {
			return nil, e
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func segmentFileDigest(d protocol.SegmentDescription) string {
	raw, _ := json.Marshal(d)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func visualSegmentView(ctx context.Context, tx *sql.Tx, owner string, scope protocol.SegmentHandoff) (VisualSegmentBatch, error) {
	var out VisualSegmentBatch
	state, m, e := visualSegmentRead(ctx, tx, owner, scope)
	if e != nil {
		return out, e
	}
	out.State = state
	out.Labels = m.Labels
	out.Items = []VisualSegmentOriginal{}
	files, e := visualSegmentFiles(ctx, tx, owner, scope)
	if e != nil {
		return out, e
	}
	if state == "sealed" || state == "published" {
		if len(files) != len(m.Files) {
			return out, archiveConflict("segment_handoff_files_incomplete")
		}
	}
	for _, f := range files {
		if f.Ordinal < 0 || f.Ordinal >= len(m.Files) || f.Descriptor != segmentFileDigest(m.Files[f.Ordinal]) {
			return out, archiveConflict("segment_handoff_files_incomplete")
		}
		a := archiveAsset(owner, f)
		d := m.Files[f.Ordinal]
		if a.Kind != "video" || a.MIMEType != d.MIME || a.ByteSize != d.Bytes || a.OriginalFilename != d.Filename || a.StorageVersion != 2 {
			return out, archiveConflict("segment_handoff_files_incomplete")
		}
		var file File
		if json.Unmarshal(f.Snapshot.Result, &file) != nil {
			return out, archiveConflict("segment_snapshot_invalid")
		}
		out.Items = append(out.Items, VisualSegmentOriginal{file, d.SHA})
	}
	return out, nil
}

// StageVisualSegmentFile keeps bytes invisible until an exact complete group is
// published. Each invocation owns a fresh physical leaf; an uncertain SQL commit
// retains it. Replays still consume and verify the exact original bytes.
func (s *Store) StageVisualSegmentFile(ctx context.Context, owner string, scope protocol.SegmentHandoff, manifest protocol.SegmentManifest, ordinal int, input *os.File, fresh func(context.Context) error) (out VisualSegmentBatch, err error) {
	if s.policies["visual"] == nil || fresh == nil || !segment(owner) || input == nil {
		return out, archiveConflict("segment_handoff_invalid")
	}
	if err = segmentScope(scope, manifest); err != nil {
		return out, err
	}
	if ordinal < 0 || ordinal >= len(manifest.Files) {
		return out, archiveConflict("segment_handoff_invalid")
	}
	if err = fresh(ctx); err != nil {
		return out, err
	}
	desc := manifest.Files[ordinal]
	before, err := input.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != desc.Bytes {
		return out, archiveConflict("segment_original_changed")
	}
	directory, err := privatefile.OpenDirectory(s.root, filepath.Join("accounts", owner, "library", "assets"), true)
	if err != nil {
		return out, err
	}
	defer directory.Close()
	leaf := uuid.NewString() + ".mp4"
	hash := sha256.New()
	reader := io.TeeReader(uploadReader{ctx, io.NewSectionReader(input, 0, desc.Bytes)}, hash)
	_, err = directory.Replace(ctx, leaf, reader, desc.Bytes, func(old *os.File) error {
		if old != nil {
			return archiveConflict("segment_original_changed")
		}
		if hex.EncodeToString(hash.Sum(nil)) != desc.SHA {
			return archiveConflict("segment_original_changed")
		}
		after, e := input.Stat()
		if e != nil || !sameOriginalVersion(before, after) {
			return archiveConflict("segment_original_changed")
		}
		_, e = mediafile.ValidateOriginalReader(ctx, desc.Filename, desc.MIME, input, desc.Bytes, 2<<30)
		return e
	})
	if err != nil {
		return out, err
	}
	staged, e := directory.Open(leaf, desc.Bytes)
	if e != nil {
		return out, e
	}
	defer staged.Close()
	leafVersion, e := staged.Stat()
	if e != nil {
		return out, e
	}
	keep := false
	defer func() {
		if !keep {
			_ = directory.RemoveFile(context.WithoutCancel(ctx), leaf, func(f *os.File) error {
				info, e := f.Stat()
				if e != nil || !info.Mode().IsRegular() || !sameOriginalVersion(leafVersion, info) {
					return archiveConflict("segment_original_changed")
				}
				return nil
			})
		}
	}()
	key := visualSegmentKey(scope)
	a := Asset{ID: uuid.NewString(), OwnerID: owner, OriginalFilename: desc.Filename, DisplayName: manifest.Labels[ordinal], StorageKey: leaf, StorageVersion: 2, Kind: "video", MIMEType: desc.MIME, ByteSize: desc.Bytes, CreatedAt: refTime(), UpdatedAt: refTime()}
	result, _ := json.Marshal(a.File())
	metadata, _ := json.Marshal(archiveSnapshot{Asset: archiveMetadata{a.OriginalFilename, a.DisplayName, a.StorageKey, 2, a.Kind, a.MIMEType, a.ByteSize}, Result: result})
	scopeRaw, _ := json.Marshal(scope)
	manifestRaw, _ := json.Marshal(manifest)
	stored := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		state, _, e := visualSegmentRead(ctx, tx, owner, scope)
		if e == sql.ErrNoRows {
			_, e = tx.ExecContext(ctx, `INSERT INTO asset_video_segment_handoff_batches(owner_user_id,batch_id,source_sha256,scope,manifest,state,created_at) VALUES(?,?,?,?,?,'staging',?)`, owner, key.BatchID, key.SourceSHA, string(scopeRaw), string(manifestRaw), refTime())
			state = "staging"
		}
		if e != nil {
			return e
		}
		if state == "aborted" {
			return archiveConflict("segment_handoff_aborted")
		}
		files, e := visualSegmentFiles(ctx, tx, owner, scope)
		if e != nil {
			return e
		}
		found := false
		for _, f := range files {
			if f.Ordinal == ordinal {
				if f.Descriptor != segmentFileDigest(desc) {
					return archiveConflict("segment_original_changed")
				}
				found = true
			}
		}
		if !found {
			if state != "staging" {
				return archiveConflict("segment_handoff_decided")
			}
			r, e := tx.ExecContext(ctx, `INSERT INTO asset_video_segment_handoff_files(owner_user_id,batch_id,ordinal,asset_id,descriptor_sha256,metadata_snapshot) VALUES(?,?,?,?,?,?)`, owner, key.BatchID, ordinal, a.ID, segmentFileDigest(desc), string(metadata))
			if e != nil {
				return e
			}
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return archiveConflict("segment_write_unconfirmed")
			}
			stored = true
			var actualID, actualDesc, actualRaw string
			if e = tx.QueryRowContext(ctx, `SELECT asset_id,descriptor_sha256,CAST(metadata_snapshot AS TEXT) FROM asset_video_segment_handoff_files WHERE owner_user_id=? AND batch_id=? AND ordinal=?`, owner, key.BatchID, ordinal).Scan(&actualID, &actualDesc, &actualRaw); e != nil {
				return e
			}
			if actualID != a.ID || actualDesc != segmentFileDigest(desc) || actualRaw != string(metadata) {
				return archiveConflict("segment_write_unconfirmed")
			}
		}
		files, e = visualSegmentFiles(ctx, tx, owner, scope)
		if e != nil {
			return e
		}
		if len(files) == len(manifest.Files) && state == "staging" {
			_, e = tx.ExecContext(ctx, `UPDATE asset_video_segment_handoff_batches SET state='sealed' WHERE owner_user_id=? AND batch_id=? AND state='staging'`, owner, key.BatchID)
			if e != nil {
				return e
			}
		}
		out, e = visualSegmentView(ctx, tx, owner, scope)
		if e != nil {
			return e
		}
		return fresh(ctx)
	})
	var unknown *sqlite.CommitError
	if err == nil && stored || errors.As(err, &unknown) {
		keep = true
	}
	return out, err
}
func (s *Store) InspectVisualSegmentBatch(ctx context.Context, owner string, scope protocol.SegmentHandoff, fresh func(context.Context) error) (out VisualSegmentBatch, err error) {
	if fresh == nil {
		return out, archiveConflict("segment_handoff_invalid")
	}
	if err = fresh(ctx); err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = visualSegmentView(ctx, tx, owner, scope)
	if err != nil {
		return out, err
	}
	if err = fresh(ctx); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func (s *Store) SettleVisualSegmentBatch(ctx context.Context, owner string, scope protocol.SegmentHandoff, publish bool, fresh func(context.Context) error) (out VisualSegmentBatch, err error) {
	if fresh == nil || s.policies["visual"] == nil {
		return out, archiveConflict("segment_handoff_invalid")
	}
	if err = scope.Validate(); err != nil {
		return out, err
	}
	key := visualSegmentKey(scope)
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if e := fresh(ctx); e != nil {
			return e
		}
		state, m, e := visualSegmentRead(ctx, tx, owner, scope)
		if e != nil {
			return e
		}
		target := "aborted"
		if publish {
			target = "published"
		}
		if state == target {
			out, e = visualSegmentView(ctx, tx, owner, scope)
			return e
		}
		if state == "published" || state == "aborted" || (publish && state != "sealed") {
			return archiveConflict("segment_handoff_decided")
		}
		files, e := visualSegmentFiles(ctx, tx, owner, scope)
		if e != nil {
			return e
		}
		if publish {
			view, e := visualSegmentView(ctx, tx, owner, scope)
			if e != nil {
				return e
			}
			if len(view.Items) != len(m.Files) {
				return archiveConflict("segment_handoff_files_incomplete")
			}
			projection := ""
			var revision int64
			var deleted bool
			e = tx.QueryRowContext(ctx, `SELECT id,resource_revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='visual' AND resource_kind='canvas' AND resource_id=?`, owner, scope.Target.Project).Scan(&projection, &revision, &deleted)
			if scope.Target.NewTitle != nil {
				if e != sql.ErrNoRows {
					return archiveConflict("segment_target_projection_conflict")
				}
				projection = uuid.NewString()
				revision = 0
				_, e = tx.ExecContext(ctx, `INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,deleted,revision,updated_at) VALUES(?,?,'visual','canvas',?,0,0,0,?)`, projection, owner, scope.Target.Project, refTime())
			} else {
				if e != nil {
					return e
				}
				if deleted || revision != *scope.Target.Expected {
					return fault.New(503, "segment_target_projection_pending", "目标画布引用尚未核对")
				}
			}
			if e != nil {
				return e
			}
			var pending int
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM asset_reference_intents WHERE reference_set_id=? AND state='prepared'`, projection).Scan(&pending); e != nil {
				return e
			}
			if pending != 0 {
				return fault.New(503, "segment_target_projection_pending", "目标画布仍有引用变更待确认")
			}
			for i, f := range files {
				a := archiveAsset(owner, f)
				path, e := s.path(a)
				if e != nil {
					return e
				}
				info, e := os.Lstat(path)
				if e != nil {
					return e
				}
				original, _, e := s.openOriginal(path, info, a)
				if e != nil {
					return e
				}
				before, e := original.Stat()
				if e != nil {
					original.Close()
					return e
				}
				h := sha256.New()
				n, e := io.Copy(h, uploadReader{ctx, original})
				after, afterErr := original.Stat()
				original.Close()
				if e != nil || afterErr != nil || n != m.Files[i].Bytes || hex.EncodeToString(h.Sum(nil)) != m.Files[i].SHA || !sameOriginalVersion(before, after) {
					return archiveConflict("segment_original_changed")
				}
				stamp := refTime()
				_, e = tx.ExecContext(ctx, `INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,0,?,?)`, a.ID, owner, a.OriginalFilename, a.DisplayName, a.StorageKey, a.StorageVersion, a.Kind, a.MIMEType, a.ByteSize, stamp, stamp)
				if e != nil {
					return e
				}
				_, e = tx.ExecContext(ctx, `INSERT INTO asset_visual_project_links(id,owner_user_id,project_id,asset_id,display_name,revision,created_at,updated_at) VALUES(?,?,?,?,?,0,?,?)`, uuid.NewString(), owner, scope.Target.Project, a.ID, m.Labels[i], stamp, stamp)
				if e != nil {
					return e
				}
				_, e = tx.ExecContext(ctx, `INSERT INTO asset_reference_pins(reference_set_id,asset_id,owner_user_id) VALUES(?,?,?)`, projection, a.ID, owner)
				if e != nil {
					return e
				}
				actual, e := describe(ctx, tx, owner, a.ID)
				if e != nil {
					return e
				}
				if !sameOriginalPublication(a, actual) {
					return archiveConflict("segment_write_unconfirmed")
				}
				var links, pins int
				if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM asset_visual_project_links WHERE owner_user_id=? AND project_id=? AND asset_id=? AND display_name=?`, owner, scope.Target.Project, a.ID, m.Labels[i]).Scan(&links); e != nil {
					return e
				}
				if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM asset_reference_pins WHERE reference_set_id=? AND asset_id=? AND owner_user_id=?`, projection, a.ID, owner).Scan(&pins); e != nil {
					return e
				}
				if links != 1 || pins != 1 {
					return archiveConflict("segment_write_unconfirmed")
				}

			}
			r, e := tx.ExecContext(ctx, `UPDATE asset_reference_sets SET resource_revision=?,revision=revision+1,updated_at=? WHERE id=? AND resource_revision=? AND deleted=0`, revision+1, refTime(), projection, revision)
			if e != nil {
				return e
			}
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return archiveConflict("segment_write_unconfirmed")
			}
			var actualRevision int64
			if e = tx.QueryRowContext(ctx, `SELECT resource_revision FROM asset_reference_sets WHERE id=? AND deleted=0`, projection).Scan(&actualRevision); e != nil {
				return e
			}
			if actualRevision != revision+1 {
				return archiveConflict("segment_write_unconfirmed")
			}
		} else {
			for _, f := range files {
				if e := scheduleDeletion(ctx, tx, archiveAsset(owner, f)); e != nil {
					return e
				}
			}
		}
		r, e := tx.ExecContext(ctx, `UPDATE asset_video_segment_handoff_batches SET state=? WHERE owner_user_id=? AND batch_id=? AND state=?`, target, owner, key.BatchID, state)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil || n != 1 {
			return archiveConflict("segment_write_unconfirmed")
		}
		out, e = visualSegmentView(ctx, tx, owner, scope)
		if e != nil {
			return e
		}
		if out.State != target {
			return archiveConflict("segment_write_unconfirmed")
		}
		return fresh(ctx)
	})
	return out, err
}
