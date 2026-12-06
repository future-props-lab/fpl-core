// Package workspacefiles preserves explicitly selected private workspace files.
// It grants no resource authority and never follows historical absolute paths.
package workspacefiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type File struct {
	Path, SHA256 string
	Bytes        int64
}

func conflict() error {
	return fmt.Errorf("工作空间文件缺失、变化或范围无效；未发布替代内容")
}
func valid(p string) bool {
	return p != "." && path.IsAbs(p) == false && path.Clean(p) == p && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, "\\\x00")
}
func digest(ctx context.Context, f *os.File, limit int64) (string, int64, error) {
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() < 0 || before.Size() > limit {
		return "", 0, conflict()
	}
	h := sha256.New()
	buffer := make([]byte, 64<<10)
	r := io.NewSectionReader(f, 0, before.Size()+1)
	var total int64
	for {
		if e = ctx.Err(); e != nil {
			return "", 0, e
		}
		n, readErr := r.Read(buffer)
		if n > 0 {
			h.Write(buffer[:n])
			total += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
	after, e := f.Stat()
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.ModTime() != after.ModTime() || total != before.Size() {
		return "", 0, conflict()
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}

// Snapshot includes every regular descendant of an explicitly selected directory.
// Unknown links and special files fail rather than silently disappear.
func Snapshot(ctx context.Context, root, relative string, maxFiles int, maxBytes, maxFile int64) ([]File, error) {
	if !valid(relative) || maxFiles < 1 || maxBytes < 1 || maxFile < 1 {
		return nil, conflict()
	}
	dir, e := privatefile.OpenDirectory(root, relative, false)
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	out := []File{}
	var total int64
	var walk func(*privatefile.Directory, string, int) error
	walk = func(d *privatefile.Directory, prefix string, depth int) error {
		if depth > 64 {
			return conflict()
		}
		names, e := d.Names()
		if e != nil {
			return e
		}
		slices.Sort(names)
		for _, name := range names {
			if name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
				return conflict()
			}
			p := path.Join(prefix, name)
			f, e := d.Open(name, maxFile)
			if errors.Is(e, privatefile.ErrNotRegular) {
				child, e := d.Child(name, false)
				if e != nil {
					return e
				}
				e = walk(child, p, depth+1)
				child.Close()
				if e != nil {
					return e
				}
				continue
			}
			if e != nil {
				return e
			}
			sha, n, e := digest(ctx, f, maxFile)
			f.Close()
			if e != nil {
				return e
			}
			total += n
			if total > maxBytes || len(out) >= maxFiles {
				return conflict()
			}
			out = append(out, File{p, sha, n})
		}
		return nil
	}
	if e = walk(dir, relative, 0); e != nil {
		return nil, e
	}
	return out, nil
}
func open(root string, f File) (*privatefile.Directory, *os.File, error) {
	if !valid(f.Path) || len(f.SHA256) != 64 || f.Bytes < 0 {
		return nil, nil, conflict()
	}
	dir, e := privatefile.OpenDirectory(root, path.Dir(f.Path), false)
	if e != nil {
		return nil, nil, e
	}
	file, e := dir.Open(path.Base(f.Path), f.Bytes)
	if e != nil {
		dir.Close()
		return nil, nil, e
	}
	return dir, file, nil
}
func Verify(ctx context.Context, root string, files []File) error {
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Path] {
			return conflict()
		}
		seen[f.Path] = true
		d, held, e := open(root, f)
		if e != nil {
			return e
		}
		sha, n, e := digest(ctx, held, f.Bytes)
		current, again := d.Open(path.Base(f.Path), f.Bytes)
		if e == nil && again == nil {
			a, _ := held.Stat()
			b, _ := current.Stat()
			if a == nil || b == nil || !os.SameFile(a, b) {
				e = conflict()
			}
		}
		if current != nil {
			current.Close()
		}
		held.Close()
		d.Close()
		if e != nil {
			return e
		}
		if again != nil || sha != f.SHA256 || n != f.Bytes {
			return conflict()
		}
	}
	return ctx.Err()
}
func Copy(ctx context.Context, source, target string, files []File) error {
	if source == target {
		return conflict()
	}
	if e := Verify(ctx, source, files); e != nil {
		return e
	}
	for _, f := range files {
		from, held, e := open(source, f)
		if e != nil {
			return e
		}
		to, e := privatefile.OpenDirectory(target, path.Dir(f.Path), true)
		if e != nil {
			held.Close()
			from.Close()
			return e
		}
		h := sha256.New()
		var n int64
		reader := &countReader{reader: io.TeeReader(io.NewSectionReader(held, 0, f.Bytes+1), h), n: &n}
		_, e = to.Replace(ctx, path.Base(f.Path), reader, f.Bytes, func(prior *os.File) error {
			if n != f.Bytes || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
				return conflict()
			}
			current, e := from.Open(path.Base(f.Path), f.Bytes)
			if e != nil {
				return e
			}
			defer current.Close()
			a, e := held.Stat()
			if e != nil {
				return e
			}
			b, e := current.Stat()
			if e != nil || !os.SameFile(a, b) || a.Size() != b.Size() || a.ModTime() != b.ModTime() {
				return conflict()
			}
			if prior != nil {
				sha, n, e := digest(ctx, prior, f.Bytes)
				if e != nil {
					return e
				}
				if sha != f.SHA256 || n != f.Bytes {
					return conflict()
				}
			}
			return ctx.Err()
		})
		to.Close()
		held.Close()
		from.Close()
		if e != nil {
			return e
		}
	}
	if e := Verify(ctx, source, files); e != nil {
		return e
	}
	return Verify(ctx, target, files)
}

type countReader struct {
	reader io.Reader
	n      *int64
}

func (r *countReader) Read(p []byte) (int, error) {
	n, e := r.reader.Read(p)
	*r.n += int64(n)
	return n, e
}
