package mediafile

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type originalReaderAt struct {
	context.Context
	io.ReaderAt
}

func (r originalReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.ReaderAt.ReadAt(p, offset)
}

// ValidateOriginalReader accepts only bytes that may be stored unchanged. ZIP
// and OOXML remain opaque originals: their inventory is inspected without
// extracting paths or inflating members, matching Validate. SVG/GLB have their
// existing 2/50 MiB format bounds; other bodies remain on the caller's ReaderAt.
func ValidateOriginalReader(ctx context.Context, filename, declared string, source io.ReaderAt, size, maxBytes int64) (Info, error) {
	info, err := ValidateReader(ctx, filename, declared, source, size, maxBytes)
	var public *fault.Error
	if !errors.As(err, &public) || public.Code != "complete_file_validation_required" {
		return info, err
	}
	bad := func() (Info, error) {
		return Info{}, fault.New(422, "invalid_file_content", "文件内容或内部结构无效")
	}
	extension := strings.ToLower(filepath.Ext(filename))
	reader := originalReaderAt{ctx, source}
	if extension == ".svg" || extension == ".glb" {
		raw, err := io.ReadAll(io.NewSectionReader(reader, 0, size))
		if err != nil {
			return Info{}, err
		}
		info, stored, err := Validate(filename, declared, raw, maxBytes)
		if err != nil {
			return Info{}, err
		}
		if !bytes.Equal(raw, stored) {
			return Info{}, fault.New(422, "original_normalization_required", "归档原件需要规范化，不能在导入时改变已校验内容")
		}
		return info, nil
	}
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		if ctx.Err() != nil {
			return Info{}, ctx.Err()
		}
		return bad()
	}
	if extension != ".zip" {
		required := map[string]string{".docx": "word/document.xml", ".xlsx": "xl/workbook.xml", ".pptx": "ppt/presentation.xml"}
		found := map[string]*zip.File{}
		for _, file := range archive.File {
			found[file.Name] = file
		}
		for _, name := range []string{"[Content_Types].xml", "_rels/.rels", required[extension]} {
			file := found[name]
			if file == nil || file.UncompressedSize64 == 0 || file.Flags&1 != 0 {
				return bad()
			}
		}
	}
	var head [512]byte
	n, readError := reader.ReadAt(head[:min(size, 512)], 0)
	if readError != nil && readError != io.EOF {
		return Info{}, readError
	}
	return headerInfo(filename, declared, head[:n], size, maxBytes)
}
