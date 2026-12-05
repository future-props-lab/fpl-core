package filebrowser

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

func foldImport(p string) string { return textutil.Fold(p) }

// DirectoryImport computes the source-compatible fingerprint before creating any facts.
// Open must return a fresh immutable reader every time; HTTP supplies private staged files.
func DirectoryImport(ctx context.Context, requestID string, parentID *string, files []ImportMember) (ImportBatch, error) {
	b := ImportBatch{RequestID: requestID, ParentID: parentID, Members: files}
	var total int64
	if len(files) > ImportMaxEntries {
		return b, importInvalid()
	}
	seed := make([][]any, 0, len(files))
	for i := range files {
		if files[i].Directory || files[i].Open == nil {
			return b, importInvalid()
		}
		if files[i].Size < 0 || files[i].Size > ImportMaxBytes-total {
			return b, importInvalid()
		}
		total += files[i].Size
		p, err := ImportPath(files[i].Path)
		if err != nil {
			return b, err
		}
		files[i].Path = p
		seed = append(seed, []any{p, files[i].Size})
	}
	raw, err := jsonio.PythonJSON(seed)
	if err != nil {
		return b, err
	}
	digest := sha256.New()
	digest.Write(raw)
	for i := range files {
		file, err := files[i].Open()
		if err != nil {
			return b, err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(digest, hash), &importReader{ctx: ctx, in: io.LimitReader(file, files[i].Size+1)})
		closeErr := file.Close()
		if err != nil {
			return b, err
		}
		if closeErr != nil {
			return b, closeErr
		}
		if n != files[i].Size {
			return b, importInvalid()
		}
		files[i].SHA256 = hex.EncodeToString(hash.Sum(nil))
	}
	b.Fingerprint = hex.EncodeToString(digest.Sum(nil))
	return b, ValidateImport(b)
}

func ArchiveImport(ctx context.Context, requestID string, parentID *string, source io.ReaderAt, size int64) (ImportBatch, error) {
	b := ImportBatch{RequestID: requestID, ParentID: parentID, Members: []ImportMember{}}
	if size < 0 || size > ImportMaxBytes {
		return b, fault.New(413, "import_capacity", "ZIP 不能超过 256 MiB")
	}
	if err := boundedImportDirectory(source, size); err != nil {
		return b, err
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, &importReader{ctx: ctx, in: io.NewSectionReader(source, 0, size)}); err != nil {
		return b, err
	}
	b.Fingerprint = hex.EncodeToString(digest.Sum(nil))
	z, err := zip.NewReader(source, size)
	if err != nil {
		return b, importInvalid()
	}
	if len(z.File) > ImportMaxEntries {
		return b, importInvalid()
	}
	var total int64
	for _, file := range z.File {
		p, err := ImportPath(file.Name)
		if err != nil {
			return b, err
		}
		if file.Flags&1 != 0 || file.Mode()&os.ModeSymlink != 0 || file.UncompressedSize64 > uint64(ImportMaxBytes-total) {
			return b, importInvalid()
		}
		m := ImportMember{Path: p, Directory: file.FileInfo().IsDir(), Size: int64(file.UncompressedSize64), Open: file.Open}
		total += m.Size
		if m.Directory && m.Size != 0 {
			return b, importInvalid()
		}
		if !m.Directory {
			input, err := file.Open()
			if err != nil {
				return b, importInvalid()
			}
			hash := sha256.New()
			n, err := io.Copy(hash, &importReader{ctx: ctx, in: io.LimitReader(input, m.Size+1)})
			closeErr := input.Close()
			if err != nil || closeErr != nil || n != m.Size {
				return b, fault.New(422, "invalid_archive", "ZIP 内容已损坏："+strconv.Quote(p))
			}
			m.SHA256 = hex.EncodeToString(hash.Sum(nil))
		}
		b.Members = append(b.Members, m)
	}
	return b, ValidateImport(b)
}
