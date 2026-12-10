package resources

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

type Upload struct {
	ID            string `json:"id"`
	ResourceID    string `json:"resource_id"`
	Name          string `json:"name"`
	MIMEType      string `json:"mime_type"`
	ByteSize      int64  `json:"byte_size"`
	ApplicationID string `json:"application_id"`
}
type UploadProgress struct {
	ID        string `json:"id"`
	Offset    int64  `json:"offset"`
	Completed bool   `json:"completed,omitempty"`
}

func (l *Library) uploadRoot() (string, error) {
	return privatefile.CheckRoot(filepath.Join(filepath.Dir(l.root), "uploads"))
}
func (l *Library) Begin(ctx context.Context, name, mime, application string, size int64) (UploadProgress, error) {
	l.uploads.Lock()
	defer l.uploads.Unlock()
	if size < 0 || size > MaxBytes {
		return UploadProgress{}, fault.New(413, "resource_too_large", "文件超过资源大小限制")
	}
	if len(mime) > 160 || !mimePattern.MatchString(mime) {
		return UploadProgress{}, fault.New(422, "validation", "文件媒体类型无效")
	}
	root, err := l.uploadRoot()
	if err != nil {
		return UploadProgress{}, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return UploadProgress{}, err
	}
	if len(entries) >= 4 {
		return UploadProgress{}, fault.New(409, "upload_busy", "请先完成或取消现有文件上传")
	}
	id, err := newID()
	if err != nil {
		return UploadProgress{}, err
	}
	resourceID, err := newID()
	if err != nil {
		return UploadProgress{}, err
	}
	path := filepath.Join(root, id)
	if err := os.Mkdir(path, 0700); err != nil {
		return UploadProgress{}, err
	}
	if name != "" {
		name = filepath.Base(name)
	}
	if err := privatefile.JSON(filepath.Join(path, "metadata.json"), Upload{ID: id, ResourceID: resourceID, Name: name, MIMEType: mime, ByteSize: size, ApplicationID: application}); err != nil {
		return UploadProgress{}, err
	}
	f, err := os.OpenFile(filepath.Join(path, "data"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return UploadProgress{}, err
	}
	err = f.Close()
	return UploadProgress{ID: id}, err
}

func (l *Library) upload(ctx context.Context, raw, application string) (Upload, string, *protocol.Resource, error) {
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return Upload{}, "", nil, fault.New(422, "validation", "上传编号无效")
	}
	id := parsed.String()
	root, err := l.uploadRoot()
	if err != nil {
		return Upload{}, "", nil, err
	}
	dir := filepath.Join(root, id)
	receipt, err := l.store.Config(ctx, "upload-receipt:"+id, json.RawMessage(`null`))
	if err != nil {
		return Upload{}, "", nil, err
	}
	if receipt.Revision > 0 {
		var r protocol.Resource
		if err := json.Unmarshal(receipt.Value, &r); err != nil {
			return Upload{}, "", nil, err
		}
		if r.ApplicationID != application {
			return Upload{}, "", nil, fault.New(403, "forbidden", "上传不属于当前应用")
		}
		return Upload{ID: id}, dir, &r, nil
	}
	if _, err := privatefile.CheckRoot(dir); err != nil {
		return Upload{}, "", nil, fault.New(404, "not_found", "上传不存在")
	}
	data, err := privatefile.Read(filepath.Join(dir, "metadata.json"), 16<<10)
	if err != nil {
		return Upload{}, "", nil, err
	}
	var metadata Upload
	if err := json.Unmarshal(data, &metadata); err != nil {
		return Upload{}, "", nil, err
	}
	if metadata.ID != id || metadata.ApplicationID != application {
		return Upload{}, "", nil, fault.New(403, "forbidden", "上传不属于当前应用")
	}
	info, err := os.Lstat(filepath.Join(dir, "data"))
	if err != nil || !info.Mode().IsRegular() {
		return Upload{}, "", nil, fault.New(422, "upload_conflict", "上传文件不可用")
	}
	return metadata, dir, nil, nil
}
func (l *Library) UploadStatus(ctx context.Context, id, application string) (UploadProgress, error) {
	l.uploads.Lock()
	defer l.uploads.Unlock()
	metadata, dir, receipt, err := l.upload(ctx, id, application)
	if err != nil {
		return UploadProgress{}, err
	}
	if receipt != nil {
		return UploadProgress{ID: metadata.ID, Offset: receipt.ByteSize, Completed: true}, nil
	}
	info, err := os.Stat(filepath.Join(dir, "data"))
	if err != nil {
		return UploadProgress{}, err
	}
	return UploadProgress{ID: metadata.ID, Offset: info.Size()}, nil
}
func (l *Library) Append(ctx context.Context, id, application string, offset int64, data []byte) (UploadProgress, error) {
	l.uploads.Lock()
	defer l.uploads.Unlock()
	if len(data) > 1<<20 {
		return UploadProgress{}, fault.New(422, "validation", "上传分块过大")
	}
	metadata, dir, receipt, err := l.upload(ctx, id, application)
	if err != nil {
		return UploadProgress{}, err
	}
	if receipt != nil {
		return UploadProgress{}, fault.New(409, "upload_conflict", "文件上传已完成")
	}
	f, err := os.OpenFile(filepath.Join(dir, "data"), os.O_RDWR, 0600)
	if err != nil {
		return UploadProgress{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return UploadProgress{}, err
	}
	size := info.Size()
	if offset < 0 || offset > size || offset+int64(len(data)) > metadata.ByteSize {
		return UploadProgress{}, fault.New(409, "upload_conflict", "上传分块位置不匹配")
	}
	if offset < size {
		old := make([]byte, len(data))
		n, err := f.ReadAt(old, offset)
		if (err != nil && err != io.EOF) || n != len(data) || !bytes.Equal(old, data) {
			return UploadProgress{}, fault.New(409, "upload_conflict", "上传分块内容冲突")
		}
		return UploadProgress{ID: metadata.ID, Offset: size}, nil
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		return UploadProgress{}, err
	}
	if err := f.Sync(); err != nil {
		return UploadProgress{}, err
	}
	return UploadProgress{ID: metadata.ID, Offset: size + int64(len(data))}, nil
}
func (l *Library) Finish(ctx context.Context, id, application string) (protocol.Resource, error) {
	l.uploads.Lock()
	defer l.uploads.Unlock()
	metadata, dir, receipt, err := l.upload(ctx, id, application)
	if err != nil {
		return protocol.Resource{}, err
	}
	if receipt != nil {
		if info, err := os.Lstat(dir); err == nil && info.IsDir() && !info.Mode().IsRegular() {
			_ = os.RemoveAll(dir)
		}
		return *receipt, nil
	}
	f, err := os.Open(filepath.Join(dir, "data"))
	if err != nil {
		return protocol.Resource{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return protocol.Resource{}, err
	}
	if info.Size() != metadata.ByteSize {
		return protocol.Resource{}, fault.New(409, "upload_incomplete", "文件上传尚未完成")
	}
	if metadata.ResourceID == "" {
		metadata.ResourceID, err = newID()
		if err != nil {
			return protocol.Resource{}, err
		}
		if err := privatefile.JSON(filepath.Join(dir, "metadata.json"), metadata); err != nil {
			return protocol.Resource{}, err
		}
	}
	r, err := l.Put(ctx, f, metadata.Name, metadata.MIMEType, metadata.ApplicationID, metadata.ResourceID)
	if err != nil {
		return r, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	if _, err := l.store.SaveConfig(ctx, "upload-receipt:"+metadata.ID, data, 0); err != nil {
		return r, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return r, err
	}
	return r, nil
}
func (l *Library) Abort(ctx context.Context, id, application string) (bool, error) {
	l.uploads.Lock()
	defer l.uploads.Unlock()
	_, dir, receipt, err := l.upload(ctx, id, application)
	if err != nil {
		return false, err
	}
	if receipt != nil {
		return false, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	return true, nil
}

type Chunk struct {
	protocol.Resource
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	EOF        bool   `json:"eof"`
	Data       string `json:"data_base64"`
}

func (l *Library) Chunk(ctx context.Context, id string, offset int64, limit int) (Chunk, error) {
	r, err := l.store.Resource(ctx, id)
	if err != nil {
		return Chunk{}, err
	}
	if offset < 0 || offset > r.ByteSize || limit < 1 || limit > 1<<20 {
		return Chunk{}, fault.New(422, "validation", "资源分块范围无效")
	}
	f, _, before, err := l.verifiedContent(ctx, id)
	if err != nil {
		return Chunk{}, err
	}
	defer f.Close()
	remaining := r.ByteSize - offset
	if int64(limit) > remaining {
		limit = int(remaining)
	}
	data := make([]byte, limit)
	n, err := f.ReadAt(data, offset)
	if err != nil && err != io.EOF {
		return Chunk{}, err
	}
	after, statErr := f.Stat()
	if statErr != nil || !sameFileVersion(before, after) || n != len(data) {
		return Chunk{}, fault.New(422, "resource_integrity", "资源读取期间发生变化")
	}
	next := offset + int64(n)
	return Chunk{Resource: r, Offset: offset, NextOffset: next, EOF: next == r.ByteSize, Data: base64.StdEncoding.EncodeToString(data[:n])}, nil
}
