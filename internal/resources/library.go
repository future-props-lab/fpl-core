// Package resources owns immutable, account-scoped Core artifacts.
package resources

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const MaxBytes int64 = 256 << 20

var mimePattern = regexp.MustCompile(`^[a-zA-Z0-9!#$&^_.+\-]+/[a-zA-Z0-9!#$&^_.+\-]+$`)
var shaPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Library struct {
	root          string
	store         *taskstore.Store
	uploads       sync.Mutex
	verifiedMu    sync.Mutex
	verified      map[string]verifiedFile
	verifiedClock uint64
}

func Open(root string, store *taskstore.Store) (*Library, error) {
	path, err := privatefile.CheckRoot(filepath.Join(root, "artifacts"))
	if err != nil {
		return nil, err
	}
	return &Library{root: path, store: store}, nil
}
func Initialize(root string, store *taskstore.Store) (*Library, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(root, "artifacts"), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(root, "uploads"), 0700); err != nil {
		return nil, err
	}
	return Open(root, store)
}
func newID() (string, error) {
	v := make([]byte, 16)
	if _, err := rand.Read(v); err != nil {
		return "", err
	}
	v[6] = (v[6] & 15) | 64
	v[8] = (v[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", v[:4], v[4:6], v[6:8], v[8:10], v[10:]), nil
}
func (l *Library) Put(ctx context.Context, input io.Reader, name, mime, application, id string) (protocol.Resource, error) {
	return l.put(ctx, input, name, mime, application, id, MaxBytes, nil)
}

// ImportVerified preserves an existing resource under stopped maintenance.
// It keeps the normal upload limit unchanged and requires exact size and hash.
func (l *Library) ImportVerified(ctx context.Context, input io.Reader, metadata protocol.Resource) (protocol.Resource, error) {
	if metadata.ByteSize < 0 || metadata.ByteSize > 1<<40 || !shaPattern.MatchString(metadata.SHA256) {
		return protocol.Resource{}, fault.New(422, "resource_integrity", "迁入资源描述无效")
	}
	return l.put(ctx, input, metadata.Name, metadata.MIMEType, metadata.ApplicationID, metadata.ID, metadata.ByteSize, &metadata)
}
func (l *Library) put(ctx context.Context, input io.Reader, name, mime, application, id string, limit int64, expected *protocol.Resource) (protocol.Resource, error) {
	if len(mime) > 160 || !mimePattern.MatchString(mime) {
		return protocol.Resource{}, fault.New(422, "validation", "文件媒体类型无效")
	}
	if id == "" {
		var err error
		id, err = newID()
		if err != nil {
			return protocol.Resource{}, err
		}
	}
	temp, err := os.CreateTemp(l.root, ".incoming-*")
	if err != nil {
		return protocol.Resource{}, err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(input, limit+1))
	if err != nil {
		return protocol.Resource{}, err
	}
	if n > limit {
		return protocol.Resource{}, fault.New(413, "resource_too_large", "文件超过资源大小限制")
	}
	if err := temp.Sync(); err != nil {
		return protocol.Resource{}, err
	}
	if err := temp.Close(); err != nil {
		return protocol.Resource{}, err
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	if expected != nil && (n != expected.ByteSize || sum != expected.SHA256) {
		return protocol.Resource{}, fault.New(422, "resource_integrity", "迁入资源摘要不匹配")
	}
	target := filepath.Join(l.root, sum)
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() || info.Size() != n {
			return protocol.Resource{}, fault.New(422, "resource_integrity", "资源文件校验失败")
		}
		file, err := os.Open(target)
		if err != nil {
			return protocol.Resource{}, err
		}
		prior := sha256.New()
		_, copyErr := io.Copy(prior, file)
		file.Close()
		if copyErr != nil || hex.EncodeToString(prior.Sum(nil)) != sum {
			return protocol.Resource{}, fault.New(422, "resource_integrity", "资源文件校验失败")
		}
	} else if os.IsNotExist(err) {
		if err := os.Rename(temp.Name(), target); err != nil {
			return protocol.Resource{}, err
		}
		dir, err := os.Open(l.root)
		if err != nil {
			return protocol.Resource{}, err
		}
		err = dir.Sync()
		dir.Close()
		if err != nil {
			return protocol.Resource{}, err
		}
	} else {
		return protocol.Resource{}, err
	}
	if name != "" {
		name = filepath.Base(name)
	}
	runes := []rune(name)
	if len(runes) > 240 {
		name = string(runes[:240])
	}
	return l.store.RecordResource(ctx, protocol.Resource{ID: id, Name: name, MIMEType: mime, ByteSize: n, ApplicationID: application, SHA256: sum})
}

// Content verifies the complete digest of each file version before returning
// bytes. Unchanged immutable files share verification across chunk requests.
func (l *Library) Content(ctx context.Context, id string) (*os.File, protocol.Resource, error) {
	file, resource, _, err := l.verifiedContent(ctx, id)
	return file, resource, err
}
func (l *Library) verifiedContent(ctx context.Context, id string) (*os.File, protocol.Resource, os.FileInfo, error) {
	r, err := l.store.Resource(ctx, id)
	if err != nil {
		return nil, r, nil, err
	}
	if !shaPattern.MatchString(r.SHA256) {
		return nil, r, nil, fault.New(422, "resource_integrity", "资源摘要无效")
	}
	path := filepath.Join(l.root, r.SHA256)
	f, err := openImmutableFile(path)
	if err != nil {
		return nil, r, nil, fault.New(422, "resource_unavailable", "资源文件不可用")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != r.ByteSize {
		f.Close()
		return nil, r, nil, fault.New(422, "resource_unavailable", "资源文件不可用")
	}
	revision, cacheable := fileRevisionOf(info)
	if !cacheable || !l.verifiedVersion(r.SHA256, revision) {
		h := sha256.New()
		_, err := io.CopyBuffer(h, contextReader{ctx: ctx, reader: f}, make([]byte, 128<<10))
		after, statErr := f.Stat()
		if err != nil {
			f.Close()
			return nil, r, nil, err
		}
		if statErr != nil || !sameFileVersion(info, after) || hex.EncodeToString(h.Sum(nil)) != r.SHA256 {
			f.Close()
			return nil, r, nil, fault.New(422, "resource_integrity", "资源文件校验失败")
		}
		if cacheable {
			l.rememberVerified(r.SHA256, revision)
		}
	}
	if err := ctx.Err(); err != nil {
		f.Close()
		return nil, r, nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, r, nil, err
	}
	return f, r, info, nil
}
