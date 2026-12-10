package projectarchive

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type Source struct {
	ID    string
	Bytes int64
	Open  func(context.Context) (*os.File, error)
}
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
func sha(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

// Export writes only to an already-created private temporary FD. The provider
// supplies scoped, version-checked originals and removes the FD on any error.
func Export(ctx context.Context, destination *os.File, app string, provenance, project json.RawMessage, sources []Source, limits Limits) (Manifest, error) {
	var manifest Manifest
	if err := ctx.Err(); err != nil {
		return manifest, err
	}
	if destination == nil || !application(app) || !object(provenance) || !object(project) || limits.Bytes < 1 || limits.Files < 2 {
		return manifest, invalid("项目快照范围无效")
	}
	if len(sources) > limits.Files-2 {
		return manifest, fault.New(413, "snapshot_too_many_files", "项目快照文件数量超过限制")
	}
	projectBytes, err := jsonio.PythonJSONCompact(project)
	if err != nil {
		return manifest, err
	}
	if int64(len(projectBytes)) > JSONLimit {
		return manifest, fault.New(413, "snapshot_too_large", "项目结构超过 10 MiB 限制")
	}
	total := int64(len(projectBytes))
	if total > limits.Bytes {
		return manifest, capacity()
	}
	seen := map[string]bool{}
	for _, s := range sources {
		if s.Bytes < 1 || s.Open == nil || seen[s.ID] {
			return manifest, invalid("项目素材来源无效")
		}
		seen[s.ID] = true
		if total > limits.Bytes-s.Bytes {
			return manifest, capacity()
		}
		total += s.Bytes
	}
	info, err := destination.Stat()
	if err != nil {
		return manifest, err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 || info.Mode().Perm()&0077 != 0 {
		return manifest, invalid("项目快照暂存文件不可用")
	}
	if _, err := destination.Seek(0, io.SeekStart); err != nil {
		return manifest, err
	}
	writer := zip.NewWriter(destination)
	closed := false
	defer func() {
		if !closed {
			_ = writer.Close()
		}
	}()
	writeJSON := func(name string, raw []byte) error {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0600)
		out, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = out.Write(raw)
		return err
	}
	if err := writeJSON("project.json", projectBytes); err != nil {
		return manifest, err
	}
	manifest = Manifest{Format: "future-props-project-snapshot", Version: 1, Application: app, Exported: time.Now().UTC().Format(time.RFC3339Nano), Source: append(json.RawMessage(nil), provenance...), ProjectBytes: int64(len(projectBytes)), ProjectSHA: sha(projectBytes), Assets: []Asset{}}
	for i, s := range sources {
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		entry := fmt.Sprintf("assets/%06d", i+1)
		header := &zip.FileHeader{Name: entry, Method: zip.Store}
		header.SetMode(0600)
		out, err := writer.CreateHeader(header)
		if err != nil {
			return Manifest{}, err
		}
		asset, err := copySource(ctx, s, entry, out)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Assets = append(manifest.Assets, asset)
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	raw, err := jsonio.PythonJSONCompact(manifest)
	if err != nil {
		return Manifest{}, err
	}
	if int64(len(raw)) > JSONLimit {
		return Manifest{}, capacity()
	}
	if int64(len(raw)) > limits.Bytes-total {
		return Manifest{}, capacity()
	}
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	if err := writeJSON("manifest.json", raw); err != nil {
		return Manifest{}, err
	}
	if err := writer.Close(); err != nil {
		return Manifest{}, err
	}
	closed = true
	if err := destination.Sync(); err != nil {
		return Manifest{}, err
	}
	final, err := destination.Stat()
	if err != nil {
		return Manifest{}, err
	}
	if final.Size() > limits.Bytes {
		return Manifest{}, capacity()
	}
	return manifest, nil
}
func copySource(ctx context.Context, source Source, name string, out io.Writer) (Asset, error) {
	f, err := source.Open(ctx)
	if err != nil {
		return Asset{}, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return Asset{}, err
	}
	if !before.Mode().IsRegular() || before.Size() != source.Bytes {
		return Asset{}, fault.New(409, "snapshot_source_changed", "项目素材在导出前已变化")
	}
	sum := sha256.New()
	buffer := make([]byte, 128<<10)
	n, err := io.CopyBuffer(io.MultiWriter(out, sum), contextReader{ctx, io.NewSectionReader(f, 0, source.Bytes+1)}, buffer)
	if err != nil {
		return Asset{}, err
	}
	after, err := f.Stat()
	if err != nil {
		return Asset{}, err
	}
	if n != source.Bytes || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || !os.SameFile(before, after) {
		return Asset{}, fault.New(409, "snapshot_source_changed", "项目素材在导出过程中已变化")
	}
	return Asset{ID: source.ID, Path: name, Bytes: n, SHA: hex.EncodeToString(sum.Sum(nil))}, nil
}
