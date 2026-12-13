package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediatools"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var galgameExtensions = []string{".jpg", ".jpeg", ".png", ".webp", ".avif", ".mp3", ".wav", ".m4a", ".ogg", ".mp4", ".webm", ".mov", ".ttf", ".otf", ".woff", ".woff2", ".pdf", ".txt", ".md", ".json"}

type uploadReader struct {
	ctx    context.Context
	source io.Reader
}

func (r uploadReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(b)
}
func verifyUploadInput(ctx context.Context, file *os.File, member UploadMember) error {
	if file == nil {
		return fault.New(422, "upload_changed", "上传原件不可用")
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != member.Bytes {
		return fault.New(422, "upload_changed", "上传文件摘要或长度不匹配")
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(hash, uploadReader{ctx, io.NewSectionReader(file, 0, member.Bytes)}, make([]byte, 128<<10))
	if err != nil {
		return err
	}
	if n != member.Bytes || hex.EncodeToString(hash.Sum(nil)) != member.SHA {
		return fault.New(422, "upload_changed", "上传文件摘要或长度不匹配")
	}
	return nil
}
func (s *Store) writeGalgameMember(ctx context.Context, owner, project, request, key string, ordinal int, member UploadMember, source *os.File, maximum int64, tools mediatools.Tools) (Asset, GalgameFile, error) {
	var result GalgameFile
	asset := Asset{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte("galgame-upload-asset\x00"+owner+"\x00"+project+"\x00"+request+"\x00"+strconv.Itoa(ordinal))).String(), OwnerID: owner, StorageKey: key, StorageVersion: 2, GalgameProjectID: sql.NullString{String: project, Valid: true}}
	if !slices.Contains(galgameExtensions, strings.ToLower(filepath.Ext(member.Filename))) {
		return asset, result, fault.New(422, "unsupported_file_type", "不支持此文件类型")
	}
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != member.Bytes {
		return asset, result, fault.New(422, "upload_changed", "上传文件摘要或长度不匹配")
	}
	path, err := s.path(asset)
	if err != nil {
		return asset, result, err
	}
	reserved, err := os.Lstat(path)
	if err != nil || !reserved.Mode().IsRegular() || reserved.Size() != 0 {
		return asset, result, fault.New(409, "upload_file_conflict", "上传预留原件不可用")
	}
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return asset, result, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(reserved, actual) || actual.Size() != 0 {
		return asset, result, fault.New(409, "upload_file_conflict", "上传预留原件在打开前变化")
	}
	hash := sha256.New()
	written, err := io.CopyBuffer(io.MultiWriter(file, hash), uploadReader{ctx, io.NewSectionReader(source, 0, member.Bytes)}, make([]byte, 128<<10))
	if err != nil {
		return asset, result, err
	}
	if written != member.Bytes || hex.EncodeToString(hash.Sum(nil)) != member.SHA {
		return asset, result, fault.New(422, "upload_changed", "上传文件摘要或长度不匹配")
	}
	if err := file.Sync(); err != nil {
		return asset, result, err
	}
	metadata, err := mediafile.ValidateReader(ctx, member.Filename, member.MIME, file, member.Bytes, maximum)
	if err != nil {
		return asset, result, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return asset, result, err
	}
	probe, err := tools.Inspect(ctx, file, metadata.Kind)
	if err != nil {
		return asset, result, err
	}
	if err := file.Close(); err != nil {
		return asset, result, err
	}
	stamp := now()
	asset.OriginalFilename, asset.DisplayName = metadata.Filename, strings.TrimSuffix(metadata.Filename, filepath.Ext(metadata.Filename))
	asset.Kind, asset.MIMEType, asset.ByteSize = metadata.Kind, metadata.MIME, metadata.Bytes
	asset.CreatedAt, asset.UpdatedAt = stamp, stamp
	result = GalgameFile{Description: asset.Description(), DisplayName: asset.DisplayName, CreatedAt: isoTime(stamp), UpdatedAt: isoTime(stamp), Exists: true, Inspection: &GalgameInspection{SHA: member.SHA, Inspection: probe}}
	return asset, result, nil
}

type GalgameUploadRequest struct {
	Owner, Project, Request string
	Members                 []UploadMember
	// Open supplies a new owned FD for one member. The component closes it before
	// opening the next, so a 500-member batch does not require 500 open files.
	Open      func(context.Context, int) (*os.File, error)
	Maximum   int64
	Tools     mediatools.Tools
	Authorize func(context.Context) error
}

// UploadGalgame publishes the entire batch and its exact receipt together.
// A canceled/unconfirmed commit never deletes a possibly published original.
// Inputs are owned file descriptors; no business request supplies local paths.
func (s *Store) UploadGalgame(ctx context.Context, input GalgameUploadRequest) ([]GalgameFile, error) {
	owner, project, request := input.Owner, input.Project, input.Request
	members := slices.Clone(input.Members)
	maximum, tools, active := input.Maximum, input.Tools, input.Authorize
	_, fingerprint, err := GalgameManifest(members)
	if err != nil {
		return nil, err
	}
	if err := uploadScope(owner, project, request, fingerprint); err != nil {
		return nil, err
	}
	if maximum < 1 || input.Open == nil {
		return nil, fault.New(422, "invalid_upload_count", "素材批次输入无效")
	}
	if active == nil {
		return nil, fault.New(503, "upload_access_unavailable", "上传缺少当前账号授权")
	}
	for _, member := range members {
		if member.Bytes > maximum {
			return nil, fault.New(413, "file_too_large", "文件超过上传大小限制")
		}
	}
	select {
	case s.uploadGate <- struct{}{}:
		defer func() { <-s.uploadGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := active(ctx); err != nil {
		return nil, err
	}
	if prior, err := s.FindGalgameUpload(ctx, owner, project, request, fingerprint); err != nil {
		return nil, err
	} else if prior != nil {
		for i, m := range members {
			file, err := input.Open(ctx, i)
			if err != nil {
				return nil, err
			}
			err = verifyUploadInput(ctx, file, m)
			if file != nil {
				err = errors.Join(err, file.Close())
			}
			if err != nil {
				return nil, err
			}
		}
		if err := active(ctx); err != nil {
			return nil, err
		}
		return prior, nil
	}
	stage, err := s.reserveGalgameUpload(ctx, owner, project, request, fingerprint, len(members))
	if err != nil {
		return nil, err
	}
	rollback := func(cause error) {
		var uncertain *sqlite.CommitError
		if errors.As(cause, &uncertain) {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.settleGalgameUpload(cleanup, owner, request)
	}
	assets := make([]Asset, 0, len(members))
	result := make([]GalgameFile, 0, len(members))
	for i, member := range members {
		file, err := input.Open(ctx, i)
		if err != nil {
			rollback(err)
			return nil, err
		}
		if file == nil {
			err = fault.New(422, "upload_changed", "上传原件不可用")
			rollback(err)
			return nil, err
		}
		a, view, err := s.writeGalgameMember(ctx, owner, project, request, stage.Keys[i], i, member, file, maximum, tools)
		err = errors.Join(err, file.Close())
		if err != nil {
			rollback(err)
			return nil, err
		}
		assets = append(assets, a)
		result = append(result, view)
	}
	if err := active(ctx); err != nil {
		rollback(err)
		return nil, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, found, err := galgameReceipt(ctx, tx, owner, project, request, fingerprint); err != nil {
			return err
		} else if found {
			return fault.New(409, "upload_already_completed", "上传已经完成")
		}
		if err := storyProjectScope(ctx, tx, owner, project); err != nil {
			return err
		}
		for _, a := range assets {
			if err := requireGalgameUploadWrite(tx.ExecContext(ctx, "INSERT INTO visual_assets(id,owner_user_id,galgame_project_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,2,?,?,?,0,?,?)", a.ID, owner, project, a.OriginalFilename, a.DisplayName, a.StorageKey, a.Kind, a.MIMEType, a.ByteSize, a.CreatedAt, a.UpdatedAt)); err != nil {
				return err
			}
		}
		body, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return requireGalgameUploadWrite(tx.ExecContext(ctx, "INSERT INTO asset_galgame_upload_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES(?,?,?,?,?)", owner, request, project, fingerprint, string(body)))
	})
	if err != nil {
		rollback(err)
		return nil, err
	}
	if err := s.settleGalgameUpload(ctx, owner, request); err != nil {
		return nil, fault.New(503, "upload_unconfirmed", "素材已保存，回执仍待确认")
	}
	return result, nil
}
