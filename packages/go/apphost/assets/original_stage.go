package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

// OriginalRequest describes immutable bytes and an already-authorized placement.
// It does not supply business rows, a provider task, or shared physical paths.
type OriginalRequest struct {
	Owner, RequestID, Filename, MIME, SHA256 string
	ByteSize, MaxBytes                       int64
	Placement                                Asset
}

// PreparedOriginal is a single-use physical lease. SQL publication and its
// request receipt belong to the provider. Unknown outcomes retain bytes/evidence.
type PreparedOriginal struct {
	mu                                     sync.Mutex
	store                                  *Store
	record                                 Asset
	expectedSHA, relativeScope, markerName string
	original                               *os.File
	directory, markers                     *privatefile.Directory
	originalVersion, markerVersion         os.FileInfo
	marker                                 []byte
	state                                  string
	closed                                 bool
}

func (p *PreparedOriginal) Record() Asset {
	if p == nil {
		return Asset{}
	}
	return p.record
}
func originalStageProblem(code, detail string) error { return fault.New(409, code, detail) }
func validateOriginalRequest(request OriginalRequest, source *os.File) error {
	if source == nil || !segment(request.Owner) || len(request.Owner) > 128 || request.RequestID == "" || len(request.RequestID) > 128 || !utf8.ValidString(request.RequestID) || strings.ContainsRune(request.RequestID, 0) {
		return fault.New(422, "invalid_original_request", "原件账号、请求或输入描述符无效")
	}
	if request.ByteSize <= 0 || request.ByteSize >= math.MaxInt64 || request.MaxBytes <= 0 || request.ByteSize > request.MaxBytes {
		return fault.New(422, "invalid_original_size", "原件长度或明确大小边界无效")
	}
	raw, err := hex.DecodeString(request.SHA256)
	if err != nil || len(raw) != sha256.Size || strings.ToLower(request.SHA256) != request.SHA256 {
		return fault.New(422, "invalid_original_hash", "原件SHA256无效")
	}
	placement := request.Placement
	selectors := []sql.NullString{placement.ProjectID, placement.GalgameProjectID, placement.VideoProjectID, placement.MotionProjectID, placement.FolderID}
	for _, selector := range selectors {
		if selector.Valid && (!segment(selector.String) || len(selector.String) > 128) || !selector.Valid && selector.String != "" {
			return fault.New(422, "invalid_original_placement", "原件放置范围无效")
		}
	}
	placement.ProjectID, placement.GalgameProjectID, placement.VideoProjectID, placement.MotionProjectID, placement.FolderID = sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}
	if placement != (Asset{}) {
		return fault.New(422, "invalid_original_placement", "放置描述只能包含既有项目与目录选择器")
	}
	projects := 0
	for _, selector := range selectors[:4] {
		if selector.Valid {
			projects++
		}
	}
	if projects > 1 {
		return fault.New(422, "invalid_original_placement", "原件不能同时属于多个应用项目")
	}
	return nil
}

// PrepareOriginal never changes the caller's file offset or closes its source.
// Every invocation chooses independent IDs, even for the same logical request.
func (s *Store) PrepareOriginal(ctx context.Context, request OriginalRequest, source *os.File) (*PreparedOriginal, error) {
	return s.prepareOriginal(ctx, request, source, false)
}

func (s *Store) prepareOriginal(ctx context.Context, request OriginalRequest, source *os.File, quarantine bool) (prepared *PreparedOriginal, err error) {
	if s == nil || s.db == nil || ctx == nil {
		return nil, fault.New(503, "original_stager_unavailable", "原件准备端口未连接")
	}
	if err = validateOriginalRequest(request, source); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	before, err := source.Stat()
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() != request.ByteSize {
		return nil, fault.New(422, "original_source_mismatch", "原件来源类型或长度不匹配")
	}
	input := originalStageReaderAt{ctx: ctx, file: source}
	var info mediafile.Info
	if quarantine {
		if request.Placement != (Asset{}) {
			return nil, fault.New(422, "invalid_archive_placement", "隔离原件不能携带应用放置范围")
		}
		info = mediafile.Info{Filename: "quarantined-original.bin", Extension: ".bin", Kind: "opaque", MIME: "application/octet-stream", Bytes: request.ByteSize}
	} else {
		info, err = mediafile.ValidateOriginalReader(ctx, request.Filename, request.MIME, input, request.ByteSize, request.MaxBytes)
		if err != nil {
			return nil, err
		}
	}
	after, err := source.Stat()
	if err != nil {
		return nil, err
	}
	if !sameOriginalVersion(before, after) {
		return nil, originalStageProblem("original_source_changed", "原件在格式核验期间发生变化")
	}
	record := request.Placement
	record.ID = uuid.NewString()
	record.OwnerID = request.Owner
	record.OriginalFilename = info.Filename
	record.DisplayName = info.Filename
	record.Kind = info.Kind
	record.MIMEType = info.MIME
	record.ByteSize = info.Bytes
	record.StorageKey = uuid.NewString() + info.Extension
	record.StorageVersion = 2
	record.Revision = 0
	record.CreatedAt = refTime()
	record.UpdatedAt = record.CreatedAt
	candidate, err := s.candidate(record)
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(s.root, filepath.Dir(candidate))
	if err != nil || relative == "." || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fault.New(422, "invalid_original_placement", "原件范围不能离开当前存储")
	}
	directory, err := privatefile.OpenDirectory(s.root, filepath.ToSlash(relative), true)
	if err != nil {
		return nil, err
	}
	markers, err := privatefile.OpenDirectory(s.root, originalStageDirectory, true)
	if err != nil {
		directory.Close()
		return nil, err
	}
	prepared = &PreparedOriginal{store: s, record: record, expectedSHA: request.SHA256, relativeScope: filepath.ToSlash(relative), markerName: uuid.NewString() + ".json", directory: directory, markers: markers, state: "preparing"}
	defer func() {
		if err != nil {
			if closeErr := prepared.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
			prepared = nil
		}
	}()
	if err = prepared.writeMarker(ctx, request.RequestID, "preparing"); err != nil {
		return prepared, err
	}
	counter := &originalStageCounter{reader: io.NewSectionReader(input, 0, request.ByteSize), hash: sha256.New()}
	checked := false
	_, err = directory.Replace(ctx, record.StorageKey, counter, request.ByteSize, func(prior *os.File) error {
		if prior != nil {
			return originalStageProblem("original_stage_conflict", "独占原件标识已存在")
		}
		if counter.count != request.ByteSize || hex.EncodeToString(counter.hash.Sum(nil)) != request.SHA256 {
			return fault.New(422, "original_hash_mismatch", "原件完整SHA256或长度不匹配")
		}
		latest, err := source.Stat()
		if err != nil {
			return err
		}
		if !sameOriginalVersion(before, latest) {
			return originalStageProblem("original_source_changed", "原件在复制期间发生变化")
		}
		checked = true
		return nil
	})
	if err != nil {
		// A rejected/not-yet-run publication check is proof this call did not
		// publish its final leaf. Only its own marker can then be cleaned locally.
		if !checked {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			if cleanupErr := prepared.removeMarker(cleanup); cleanupErr != nil {
				err = errors.Join(err, cleanupErr)
			}
			cancel()
		}
		return prepared, err
	}
	prepared.original, err = directory.Open(record.StorageKey, record.ByteSize)
	if err != nil {
		return prepared, err
	}
	prepared.originalVersion, err = prepared.original.Stat()
	if err != nil {
		return prepared, err
	}
	if err = prepared.verifyOriginal(ctx, prepared.original); err != nil {
		return prepared, err
	}
	if err = prepared.verifyCanonical(ctx); err != nil {
		return prepared, err
	}
	if err = prepared.writeMarker(ctx, request.RequestID, "prepared"); err != nil {
		return prepared, err
	}
	prepared.state = "prepared"
	return prepared, nil
}

func (p *PreparedOriginal) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	var problems []error
	if p.original != nil {
		problems = append(problems, p.original.Close())
	}
	if p.directory != nil {
		problems = append(problems, p.directory.Close())
	}
	if p.markers != nil {
		problems = append(problems, p.markers.Close())
	}
	return errors.Join(problems...)
}
