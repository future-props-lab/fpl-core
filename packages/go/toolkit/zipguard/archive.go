// Package zipguard checks ZIP inventories before an application reads or stages
// their contents. It never extracts archive paths into a filesystem.
package zipguard

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Limits struct {
	Entries       int
	ArchiveBytes  int64
	ExpandedBytes int64
}

func invalid() error { return fault.New(422, "invalid_archive", "归档内容无效或不完整") }
func capacity() error {
	return fault.New(413, "archive_capacity", "归档超过文件数量或大小限制")
}

// Open validates all names, types and declared lengths without decompressing
// entries. Copy must still check actual length and CRC when reading a member.
func Open(input io.ReaderAt, size int64, limits Limits) (map[string]*zip.File, error) {
	if limits.Entries < 1 || limits.ArchiveBytes < 1 || limits.ExpandedBytes < 1 {
		return nil, errors.New("invalid ZIP limits")
	}
	if size < 0 {
		return nil, invalid()
	}
	if size > limits.ArchiveBytes {
		return nil, capacity()
	}
	archive, err := zip.NewReader(input, size)
	if err != nil {
		return nil, invalid()
	}
	if len(archive.File) > limits.Entries {
		return nil, capacity()
	}
	files := make(map[string]*zip.File, len(archive.File))
	var total uint64
	for _, file := range archive.File {
		name := file.Name
		if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) || files[name] != nil || file.Flags&1 != 0 || file.Mode()&os.ModeSymlink != 0 || (file.Mode().Type() != 0 && !file.Mode().IsDir()) || (file.Method != zip.Store && file.Method != zip.Deflate) {
			return nil, invalid()
		}
		parts := strings.Split(name, "/")
		first := ""
		for _, part := range parts {
			if part == ".." {
				return nil, invalid()
			}
			if first == "" && part != "" && part != "." {
				first = part
			}
		}
		if first == "" || strings.HasSuffix(first, ":") {
			return nil, invalid()
		}
		maximum := uint64(limits.ExpandedBytes)
		if file.UncompressedSize64 > maximum || total > maximum-file.UncompressedSize64 {
			return nil, capacity()
		}
		total += file.UncompressedSize64
		files[name] = file
	}
	return files, nil
}

type reader struct {
	context.Context
	io.Reader
}

type writer struct {
	io.Writer
	failure error
}

func (w *writer) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.failure = err
	}
	return n, err
}

func (r reader) Read(buffer []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buffer)
}

// Copy streams exactly one bounded regular member, checking the ZIP reader's
// CRC and declared length through EOF. The destination belongs to the caller.
func Copy(ctx context.Context, file *zip.File, target io.Writer, maximum int64) error {
	if maximum < 0 {
		return errors.New("invalid ZIP member limit")
	}
	if file == nil || file.Mode().IsDir() {
		return invalid()
	}
	if file.UncompressedSize64 > uint64(maximum) {
		return capacity()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := file.Open()
	if err != nil {
		return invalid()
	}
	defer input.Close()
	// ZIP checks the declared size itself. LimitReader additionally bounds
	// actual decompression, including a mismatched or malicious size header.
	limit := maximum
	if limit < int64(^uint64(0)>>1) {
		limit++
	}
	destination := &writer{Writer: target}
	copied, err := io.Copy(destination, reader{Context: ctx, Reader: io.LimitReader(input, limit)})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if destination.failure != nil {
			return destination.failure
		}
		return invalid()
	}
	if copied > maximum {
		return capacity()
	}
	if uint64(copied) != file.UncompressedSize64 {
		return invalid()
	}
	return nil
}
