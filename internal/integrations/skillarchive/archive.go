package skillarchive

import (
	"archive/zip"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/archiveio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"golang.org/x/text/encoding/charmap"
)

const ArchiveLimit int64 = 20 << 20
const ExpandedLimit int64 = 100 << 20
const FileLimit = 1000

type File struct {
	Path   string
	Bytes  int64
	SHA256 string
	open   func() (io.ReadCloser, error)
}
type Plan struct {
	Name, Description, SHA256 string
	ExpandedBytes             int64
	Files                     []File
}

func invalidArchive() error {
	return fault.New(422, "invalid_skill_archive", "上传文件不是可读取的安全 Skill ZIP")
}

// Inspect checks all complete members before any persistent Skill facts exist.
// The caller must retain the same immutable private source until copying ends.
func Inspect(ctx context.Context, source io.ReaderAt, size int64) (Plan, error) {
	out := Plan{Files: []File{}}
	if size < 0 || size > ArchiveLimit {
		return out, fault.New(413, "skill_capacity", "Skill ZIP 超过 20 MiB")
	}
	if err := archiveio.CheckDirectory(source, size, 5000, 8<<20); err != nil {
		if errors.Is(err, archiveio.ErrZIPDirectoryCapacity) {
			return out, fault.New(413, "skill_capacity", "Skill ZIP 元数据超过限制")
		}
		return out, invalidArchive()
	}
	z, err := zip.NewReader(source, size)
	if err != nil {
		return out, invalidArchive()
	}
	type entry struct {
		path string
		file *zip.File
	}
	entries := []entry{}
	for _, item := range z.File {
		if strings.HasSuffix(item.Name, "/") {
			continue
		}
		name := item.Name
		if item.Flags&0x800 == 0 {
			name, err = charmap.CodePage437.NewDecoder().String(name)
			if err != nil {
				return out, invalidArchive()
			}
		}
		if !utf8.ValidString(name) || name == "" || path.IsAbs(name) || strings.ContainsAny(name, "\\\x00") || item.Flags&1 != 0 || item.Mode()&os.ModeSymlink != 0 {
			return out, invalidArchive()
		}
		for _, part := range strings.Split(name, "/") {
			if part == ".." {
				return out, invalidArchive()
			}
		}
		name = path.Clean(name)
		if name == "." || strings.HasSuffix(strings.Split(name, "/")[0], ":") {
			return out, invalidArchive()
		}
		if item.UncompressedSize64 > uint64(ExpandedLimit-out.ExpandedBytes) {
			return out, fault.New(413, "skill_capacity", "Skill 解压内容超过 100 MiB")
		}
		out.ExpandedBytes += int64(item.UncompressedSize64)
		entries = append(entries, entry{name, item})
		if len(entries) > FileLimit {
			return out, fault.New(413, "skill_capacity", "Skill 文件超过 1000 项")
		}
	}
	if len(entries) == 0 {
		return out, invalidArchive()
	}
	prefix := ""
	if !slices.ContainsFunc(entries, func(e entry) bool { return e.path == "SKILL.md" }) {
		root := strings.Split(entries[0].path, "/")[0]
		if slices.ContainsFunc(entries, func(e entry) bool { return e.path == root+"/SKILL.md" }) && !slices.ContainsFunc(entries, func(e entry) bool { return strings.Split(e.path, "/")[0] != root }) {
			prefix = root + "/"
		}
	}
	names := map[string]bool{}
	markdown := ""
	for _, entry := range entries {
		name := strings.TrimPrefix(entry.path, prefix)
		parts := strings.Split(name, "/")
		if len(parts) > 64 || utf8.RuneCountInString(name) > 1024 || strings.HasSuffix(parts[0], ":") {
			return out, invalidArchive()
		}
		for _, part := range parts {
			if part == "" || len(part) > 255 {
				return out, invalidArchive()
			}
		}
		key := textutil.Fold(name)
		if names[key] {
			return out, invalidArchive()
		}
		names[key] = true
		if key == "skill.md" {
			markdown = name
			if entry.file.UncompressedSize64 > MarkdownLimit {
				return out, invalidMetadata()
			}
		}
		out.Files = append(out.Files, File{Path: name, Bytes: int64(entry.file.UncompressedSize64), open: entry.file.Open})
	}
	for name := range names {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if names[parent] {
				return out, invalidArchive()
			}
		}
	}
	if markdown == "" {
		return out, invalidArchive()
	}
	for i := range out.Files {
		member := &out.Files[i]
		hash := sha256.New()
		var body strings.Builder
		target := io.Writer(hash)
		if member.Path == markdown {
			target = io.MultiWriter(hash, &body)
		}
		if err = member.copy(ctx, target); err != nil {
			return out, err
		}
		member.SHA256 = hex.EncodeToString(hash.Sum(nil))
		if member.Path == markdown {
			out.Name, out.Description, err = Metadata([]byte(body.String()))
			if err != nil {
				return out, err
			}
		}
	}
	slices.SortFunc(out.Files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	digest := sha256.New()
	if _, err = io.Copy(digest, &contextReader{ctx: ctx, input: io.NewSectionReader(source, 0, size)}); err != nil {
		return out, err
	}
	out.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return out, nil
}

// Copy verifies bytes again while materializing one planned original.
func (f File) Copy(ctx context.Context, target io.Writer) error {
	hash := sha256.New()
	if err := f.copy(ctx, io.MultiWriter(target, hash)); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != f.SHA256 {
		return fault.New(409, "skill_archive_changed", "Skill ZIP 在写入前已改变")
	}
	return nil
}
func (f File) copy(ctx context.Context, target io.Writer) error {
	if f.open == nil {
		return invalidArchive()
	}
	input, err := f.open()
	if err != nil {
		return invalidArchive()
	}
	defer input.Close()
	n, err := io.Copy(target, &contextReader{ctx: ctx, input: io.LimitReader(input, f.Bytes+1)})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var corrupt flate.CorruptInputError
		if errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &corrupt) {
			return invalidArchive()
		}
		return err
	}
	if n != f.Bytes {
		return invalidArchive()
	}
	return nil
}

type contextReader struct {
	ctx   context.Context
	input io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}
