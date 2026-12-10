// Package mediarender derives bounded images from an already-authorized borrowed
// original. It never selects business files or grants access to a cached image.
package mediarender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

const (
	MaxOriginalBytes int64 = 256 << 20
	MaxOutputBytes         = 16 << 20
	CacheBytes             = 32 << 20
	Algorithm              = "source-raster-webp-v1"
)

// Source is constructed by the owning application's read adapter, never decoded
// from a public request. Revalidate must recheck both live access and this exact
// business scope/revision after potentially slow work, including cache hits.
// File remains borrowed: Render neither closes it nor changes its offset.
type Source struct {
	File                       *os.File
	Owner, AssetID, Kind, MIME string
	Revision, ByteSize         int64
	Revalidate                 func(context.Context) error
}
type Variant struct{ Size, Page int }

func (v Variant) Validate() error {
	if v.Size != 128 && v.Size != 320 && v.Size != 640 && v.Size != 1280 {
		return fault.New(422, "validation_error", "缩略图尺寸无效")
	}
	if v.Page != 1 {
		return fault.New(422, "preview_page_out_of_range", "只有 PDF 支持分页预览")
	}
	return nil
}

// Result contains a derived representation only; it has no publication or
// retention authority. CacheKey binds the original SHA and requested variant.
type Result struct {
	Content                        []byte
	MIME, CacheKey, OriginalSHA256 string
	Width, Height                  int
}

// ImageEngine has no account, storage path, business schema, or service authority.
type ImageEngine interface {
	Thumbnail(context.Context, io.ReaderAt, int64, int) (Image, error)
}
type Image struct {
	Content       []byte
	SHA256        string
	Width, Height int
}
type cacheEntry struct {
	result Result
	used   uint64
}
type Renderer struct {
	engine ImageEngine
	video  ImageEngine
	slots  chan struct{}
	mu     sync.Mutex
	cache  map[string]cacheEntry
	size   int
	clock  uint64
}

func New(engine ImageEngine) *Renderer {
	return &Renderer{engine: engine, slots: make(chan struct{}, 2), cache: map[string]cacheEntry{}}
}

// NewWithVideo adds an explicitly configured video engine without changing
// the image-only constructor or granting access to a new original scope.
func NewWithVideo(image, video ImageEngine) *Renderer {
	renderer := New(image)
	renderer.video = video
	return renderer
}
func unsupported() error {
	return fault.New(422, "thumbnail_unsupported", "此素材暂不支持缩略预览")
}
func integrity() error {
	return fault.New(422, "asset_integrity", "原件在缩略图处理期间已变化")
}
func clone(r Result) Result { r.Content = bytes.Clone(r.Content); return r }
func (r *Renderer) cached(key string) (Result, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[key]
	if !ok {
		return Result{}, false
	}
	r.clock++
	entry.used = r.clock
	r.cache[key] = entry
	return clone(entry.result), true
}
func (r *Renderer) remember(key string, result Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(result.Content) > CacheBytes {
		return
	}
	if old, ok := r.cache[key]; ok {
		r.size -= len(old.result.Content)
		delete(r.cache, key)
	}
	for r.size+len(result.Content) > CacheBytes || len(r.cache) >= 128 {
		var oldest string
		var used uint64 = ^uint64(0)
		for k, v := range r.cache {
			if v.used < used {
				oldest, used = k, v.used
			}
		}
		r.size -= len(r.cache[oldest].result.Content)
		delete(r.cache, oldest)
	}
	r.clock++
	r.cache[key] = cacheEntry{clone(result), r.clock}
	r.size += len(result.Content)
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
func digest(ctx context.Context, file *os.File, size int64) (string, error) {
	h := sha256.New()
	n, err := io.Copy(h, contextReader{ctx, io.NewSectionReader(file, 0, size)})
	if err != nil {
		return "", err
	}
	if n != size {
		return "", integrity()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func unchanged(file *os.File, before os.FileInfo) error {
	after, err := file.Stat()
	if err != nil || !sameVersion(before, after) {
		return integrity()
	}
	return nil
}
func (r *Renderer) Thumbnail(ctx context.Context, s Source, v Variant) (Result, error) {
	var result Result
	if err := v.Validate(); err != nil {
		return result, err
	}
	if r == nil || s.File == nil || s.Owner == "" || s.AssetID == "" || s.Revision < 0 || s.Revalidate == nil {
		return result, fault.New(403, "media_source_required", "需要已授权的原件来源")
	}
	if !supportedThumbnailSource(s.Kind, s.MIME) {
		return result, unsupported()
	}
	if s.ByteSize <= 0 || s.ByteSize > MaxOriginalBytes {
		return result, fault.New(413, "file_too_large", "文件超过处理大小限制")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := s.Revalidate(ctx); err != nil {
		return result, err
	}
	before, err := s.File.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != s.ByteSize {
		return result, integrity()
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return result, ctx.Err()
	}
	sha, err := digest(ctx, s.File, s.ByteSize)
	if err != nil {
		return result, err
	}
	if err := unchanged(s.File, before); err != nil {
		return result, err
	}
	algorithm := Algorithm
	if s.Kind == "video" {
		algorithm = VideoAlgorithm
	}
	keyBytes, _ := json.Marshal([]any{algorithm, s.Owner, s.AssetID, s.Revision, s.MIME, s.ByteSize, sha, v.Size, v.Page})
	key := fmt.Sprintf("%x", sha256.Sum256(keyBytes))
	finish := func(out Result) (Result, error) {
		if err := unchanged(s.File, before); err != nil {
			return Result{}, err
		}
		if err := s.Revalidate(ctx); err != nil {
			return Result{}, err
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if err := unchanged(s.File, before); err != nil {
			return Result{}, err
		}
		return out, nil
	}
	if cached, ok := r.cached(key); ok {
		return finish(cached)
	}
	result = Result{CacheKey: key, OriginalSHA256: sha}
	if s.MIME == "image/svg+xml" {
		if s.ByteSize > 2<<20 {
			return Result{}, fault.New(422, "invalid_svg", "SVG 超过预览限制")
		}
		raw, err := io.ReadAll(io.NewSectionReader(s.File, 0, s.ByteSize))
		if err != nil {
			return Result{}, err
		}
		normalized, err := mediafile.NormalizeSVG(string(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
		if err != nil {
			return Result{}, fault.New(422, "invalid_svg", "SVG 无法预览")
		}
		result.Content = []byte(normalized.SVG)
		result.MIME = "image/svg+xml"
	} else {
		engine := r.engine
		if s.Kind == "video" {
			engine = r.video
		}
		if engine == nil {
			return Result{}, fault.New(503, "media_engine_unavailable", "媒体预览引擎尚未配置")
		}
		image, err := engine.Thumbnail(ctx, s.File, s.ByteSize, v.Size)
		if err != nil {
			return Result{}, err
		}
		if image.SHA256 != sha || image.Width < 1 || image.Height < 1 || image.Width > v.Size || image.Height > v.Size || len(image.Content) < 12 || len(image.Content) > MaxOutputBytes || string(image.Content[:4]) != "RIFF" || string(image.Content[8:12]) != "WEBP" {
			return Result{}, fault.New(503, "media_engine_invalid", "图片预览引擎结果无效")
		}
		result.Content = image.Content
		result.Width = image.Width
		result.Height = image.Height
		result.MIME = "image/webp"
	}
	result, err = finish(result)
	if err != nil {
		return Result{}, err
	}
	r.remember(key, result)
	return clone(result), nil
}
