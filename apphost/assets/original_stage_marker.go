package assets

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const originalStageDirectory = ".go-original-stages-v1"
const originalMarkerLimit = 64 << 10

type originalStageMarker struct {
	Schema         int                    `json:"schema_version"`
	Lease          string                 `json:"lease_id"`
	State          string                 `json:"state"`
	RequestID      string                 `json:"request_id"`
	Owner          string                 `json:"owner_user_id"`
	AssetID        string                 `json:"asset_id"`
	StorageKey     string                 `json:"storage_key"`
	SHA256         string                 `json:"sha256"`
	Filename       string                 `json:"original_filename"`
	MIME           string                 `json:"mime_type"`
	Kind           string                 `json:"media_kind"`
	StorageVersion int64                  `json:"storage_version"`
	ByteSize       int64                  `json:"byte_size"`
	Scope          originalStagePlacement `json:"placement"`
}
type originalStagePlacement struct {
	Visual  *string `json:"project_id,omitempty"`
	Galgame *string `json:"galgame_project_id,omitempty"`
	Video   *string `json:"video_editor_project_id,omitempty"`
	Motion  *string `json:"motion_compositor_project_id,omitempty"`
	Folder  *string `json:"folder_id,omitempty"`
}

func originalPlacement(record Asset) originalStagePlacement {
	value := func(item sql.NullString) *string {
		if !item.Valid {
			return nil
		}
		copy := item.String
		return &copy
	}
	return originalStagePlacement{value(record.ProjectID), value(record.GalgameProjectID), value(record.VideoProjectID), value(record.MotionProjectID), value(record.FolderID)}
}
func (p *PreparedOriginal) writeMarker(ctx context.Context, request, state string) error {
	marker := originalStageMarker{Schema: 1, Lease: p.markerName, State: state, RequestID: request, Owner: p.record.OwnerID, AssetID: p.record.ID, StorageKey: p.record.StorageKey, SHA256: p.expectedSHA, Filename: p.record.OriginalFilename, MIME: p.record.MIMEType, Kind: p.record.Kind, StorageVersion: p.record.StorageVersion, ByteSize: p.record.ByteSize, Scope: originalPlacement(p.record)}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(marker); err != nil {
		return err
	}
	raw := body.Bytes()
	if len(raw) > originalMarkerLimit {
		return fault.New(422, "invalid_original_request", "原件证据描述过长")
	}
	_, err := p.markers.Replace(ctx, p.markerName, bytes.NewReader(raw), originalMarkerLimit, func(prior *os.File) error {
		if p.markerVersion == nil {
			if prior != nil {
				return originalStageProblem("original_stage_conflict", "独占原件证据已存在")
			}
			return nil
		}
		if prior == nil {
			return originalStageProblem("original_stage_changed", "原件证据已丢失")
		}
		return p.verifyMarker(prior)
	})
	if err != nil {
		return err
	}
	file, err := p.markers.Open(p.markerName, originalMarkerLimit)
	if err != nil {
		return err
	}
	defer file.Close()
	version, err := file.Stat()
	if err != nil {
		return err
	}
	actual, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, raw) {
		return originalStageProblem("original_stage_changed", "原件证据写入未确认")
	}
	p.marker = append([]byte{}, raw...)
	p.markerVersion = version
	return nil
}
func (p *PreparedOriginal) verifyMarker(file *os.File) error { return p.verifyMarkerFile(file, true) }
func (p *PreparedOriginal) verifyMarkerFile(file *os.File, strictPreparedVersion bool) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if p.markerVersion == nil || !sameOriginalIdentity(p.markerVersion, info) || strictPreparedVersion && !sameOriginalVersion(p.markerVersion, info) || info.Mode().Perm()&0077 != 0 {
		return originalStageProblem("original_stage_changed", "原件证据描述符已变化")
	}
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, originalMarkerLimit+1))
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, p.marker) {
		return originalStageProblem("original_stage_changed", "原件证据内容已变化")
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if !sameOriginalVersion(info, after) {
		return originalStageProblem("original_stage_changed", "原件证据在读取期间变化")
	}
	return nil
}
func (p *PreparedOriginal) removeMarker(ctx context.Context) error {
	if p.markerVersion == nil {
		return originalStageProblem("original_stage_unconfirmed", "原件证据归属未确认")
	}
	return p.markers.RemoveFile(ctx, p.markerName, func(file *os.File) error { return p.verifyMarkerFile(file, false) })
}
func (p *PreparedOriginal) currentMarker() error {
	file, err := p.markers.Open(p.markerName, originalMarkerLimit)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return originalStageProblem("original_stage_unconfirmed", "原件准备证据已丢失，不能删除原件")
		}
		return err
	}
	defer file.Close()
	return p.verifyMarkerFile(file, false)
}
func (p *PreparedOriginal) bothLeavesAbsent() (bool, error) {
	marker, err := p.markers.Open(p.markerName, originalMarkerLimit)
	if err == nil {
		marker.Close()
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	original, err := p.directory.Open(p.record.StorageKey, p.record.ByteSize)
	if err == nil {
		original.Close()
		return false, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return false, err
}
func (p *PreparedOriginal) unpublished(ctx context.Context) error {
	var published bool
	err := p.store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM visual_assets WHERE id=? OR storage_key=?)`, p.record.ID, p.record.StorageKey).Scan(&published)
	if err != nil {
		return err
	}
	if published {
		return originalStageProblem("original_already_published", "已有素材记录发布此原件，不能回滚删除")
	}
	return nil
}

// DiscardKnownRollback requires the provider to have confirmed its own SQL
// rollback/loss. DB unavailability, unknown publication or altered evidence
// never grants cleanup. This only unlinks this lease's anchored original.
func (p *PreparedOriginal) DiscardKnownRollback(ctx context.Context) error {
	if ctx == nil {
		return fault.New(422, "invalid_original_context", "原件收口需要明确上下文")
	}
	if p == nil {
		return fault.New(409, "original_stage_unconfirmed", "原件准备归属缺失")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == "discarded" {
		return nil
	}
	if p.state == "committed" {
		return originalStageProblem("original_already_published", "原件已经确认发布")
	}
	if p.closed {
		return originalStageProblem("original_stage_closed", "原件准备描述符已关闭")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.unpublished(ctx); err != nil {
		return err
	}
	// Only an already-absent pair is an idempotent cleanup acknowledgement.
	// A missing, changed or replaced marker cannot authorize deleting bytes.
	absent, err := p.bothLeavesAbsent()
	if err != nil {
		return err
	}
	if absent {
		p.state = "discarded"
		return nil
	}
	if err = p.currentMarker(); err != nil {
		return err
	}
	err = p.directory.RemoveFile(ctx, p.record.StorageKey, func(file *os.File) error {
		if err := p.currentMarker(); err != nil {
			return err
		}
		if err := p.unpublished(ctx); err != nil {
			return err
		}
		return p.verifyOriginalForRemoval(ctx, file)
	})
	if err != nil {
		return err
	}
	if err = p.removeMarker(ctx); err != nil {
		return err
	}
	p.state = "discarded"
	return nil
}
func sameOriginalPublication(expected, actual Asset) bool {
	// Display name, revision and timestamps belong to the provider's mutable
	// business presentation. Immutable custody metadata and placement must match.
	return expected.ID == actual.ID && expected.OwnerID == actual.OwnerID && expected.OriginalFilename == actual.OriginalFilename && expected.Kind == actual.Kind && expected.MIMEType == actual.MIMEType && expected.ByteSize == actual.ByteSize && expected.StorageKey == actual.StorageKey && expected.StorageVersion == actual.StorageVersion && expected.ProjectID == actual.ProjectID && expected.GalgameProjectID == actual.GalgameProjectID && expected.VideoProjectID == actual.VideoProjectID && expected.MotionProjectID == actual.MotionProjectID && expected.FolderID == actual.FolderID
}

// Committed is called only after explicit SQL success. It acknowledges an
// existing owned row and the exact complete original, never creates either.
func (p *PreparedOriginal) Committed(ctx context.Context) error {
	if ctx == nil {
		return fault.New(422, "invalid_original_context", "原件收口需要明确上下文")
	}
	if p == nil {
		return fault.New(409, "original_stage_unconfirmed", "原件准备归属缺失")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == "committed" {
		return nil
	}
	if p.state == "discarded" {
		return originalStageProblem("original_stage_discarded", "原件已确认回滚")
	}
	if p.closed {
		return originalStageProblem("original_stage_closed", "原件准备描述符已关闭")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	actual, err := describe(ctx, p.store.db, p.record.OwnerID, p.record.ID)
	if err != nil {
		return err
	}
	if !sameOriginalPublication(p.record, actual) {
		return originalStageProblem("original_publication_mismatch", "已发布素材记录与准备原件不匹配")
	}
	if err = p.verifyCanonical(ctx); err != nil {
		return err
	}
	if err = p.verifyOriginal(ctx, p.original); err != nil {
		return err
	}
	// A row may be renamed or re-scoped by another provider operation during
	// long hashing. Recheck immutable metadata immediately before acknowledgement.
	actual, err = describe(ctx, p.store.db, p.record.OwnerID, p.record.ID)
	if err != nil {
		return err
	}
	if !sameOriginalPublication(p.record, actual) {
		return originalStageProblem("original_publication_mismatch", "素材范围在原件核验期间发生变化")
	}
	if err = p.removeMarker(ctx); err != nil {
		return err
	}
	p.state = "committed"
	return nil
}
