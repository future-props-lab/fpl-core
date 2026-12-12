// Package snapshothttp handles project ZIP transfer. Authorization, archive
// validation and all import/export decisions belong to the workshop.
package snapshothttp

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/projectarchive"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Serve writes a previously authorized, temporary export. The caller retains
// ownership of the file, including cleanup after a partial download.
func Serve(w http.ResponseWriter, r *http.Request, file *os.File, name string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, time.Time{}, file)
}

// Stage accepts one nonempty named file. The returned private file is ready
// to read from byte zero. Defer projectarchive.Discard immediately after a successful call.
func Stage(w http.ResponseWriter, r *http.Request, root string) (*os.File, error) {
	form := Form{MaxFile: projectarchive.DefaultLimits().Bytes, ExtraBytes: 1 << 20, RequireFilename: true}
	return projectarchive.Stage(r.Context(), root, func(dst io.Writer) error {
		_, err := form.Copy(w, r, dst)
		return err
	})
}

// Form describes the limits of one workshop's multipart snapshot endpoint.
type Form struct {
	MaxFile         int64
	ExtraBytes      int64 // Includes headers, boundaries and non-file fields.
	RequireFilename bool
}

// Copy streams one file to private staging. The caller owns the destination
// and must discard all bytes if any part of the form fails validation.
func (f Form) Copy(w http.ResponseWriter, r *http.Request, dst io.Writer) (int64, error) {
	if dst == nil || f.MaxFile <= 0 || f.MaxFile > projectarchive.DefaultLimits().Bytes || f.ExtraBytes <= 0 || f.ExtraBytes > 2<<20 {
		return 0, errors.New("项目快照接收参数无效")
	}
	if err := r.Context().Err(); err != nil {
		return 0, err
	}
	limit := f.MaxFile + f.ExtraBytes
	if r.ContentLength > limit {
		return 0, tooLarge()
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	reader, err := r.MultipartReader()
	if err != nil {
		return 0, fault.New(422, "validation_error", "需要工程包文件")
	}
	var size int64
	for {
		if err := r.Context().Err(); err != nil {
			return 0, err
		}
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, formError(r.Context(), err)
		}
		source := uploadReader{r.Context(), part}
		if part.FormName() != "file" {
			n, err := io.Copy(io.Discard, io.LimitReader(source, (1<<20)+1))
			if err != nil {
				return 0, err
			}
			if n > 1<<20 {
				return 0, tooLarge()
			}
			continue
		}
		if size != 0 {
			return 0, fault.New(422, "invalid_project_snapshot", "每次仅导入一个项目工程包")
		}
		if f.RequireFilename && part.FileName() == "" {
			return 0, fault.New(422, "validation_error", "需要工程包文件")
		}
		size, err = io.Copy(dst, io.LimitReader(source, f.MaxFile+1))
		if err != nil {
			return 0, err
		}
		if size == 0 {
			return 0, fault.New(422, "invalid_project_snapshot", "工程包文件为空")
		}
		if size > f.MaxFile {
			return 0, tooLarge()
		}
	}
	if size == 0 {
		if f.RequireFilename {
			return 0, fault.New(422, "validation_error", "需要工程包文件")
		}
		return 0, fault.New(422, "invalid_project_snapshot", "需要项目工程包文件")
	}
	return size, r.Context().Err()
}

type uploadReader struct {
	ctx  context.Context
	part io.Reader
}

func (s uploadReader) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.part.Read(p)
	if err != nil && err != io.EOF {
		return n, formError(s.ctx, err)
	}
	return n, err
}

func tooLarge() error {
	return fault.New(413, "snapshot_too_large", "工程包超过大小限制")
}

func formError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return tooLarge()
	}
	return fault.New(422, "invalid_project_snapshot", "工程包上传不完整")
}
