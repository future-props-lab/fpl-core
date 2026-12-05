package filebrowserhttp

import (
	"context"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

const ImportBodyLimit = filebrowser.ImportMaxBytes + (8 << 20)

type StagedImport struct {
	Batch     filebrowser.ImportBatch
	directory string
	archive   *os.File
}

func (s *StagedImport) Close() {
	if s.archive != nil {
		s.archive.Close()
	}
	os.RemoveAll(s.directory)
}
func invalidImportForm() error {
	return fault.New(422, "invalid_import", "导入表单无效或超过 5000 项、256 MiB 限制")
}

// DecodeImport streams multipart parts into private temporary files. It never
// uses supplied paths as local filenames and never creates persistent facts.
func DecodeImport(w http.ResponseWriter, r *http.Request, kind string) (_ *StagedImport, err error) {
	if kind != "directory" && kind != "archive" {
		return nil, invalidImportForm()
	}
	r.Body = http.MaxBytesReader(w, r.Body, ImportBodyLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, invalidImportForm()
	}
	dir, err := os.MkdirTemp("", "fpl-library-import-*")
	if err != nil {
		return nil, err
	}
	staged := &StagedImport{directory: dir}
	defer func() {
		if err != nil {
			staged.Close()
		}
	}()
	var requestID string
	var parentID *string
	var paths []string
	var files []filebrowser.ImportMember
	fields := map[string]int{}
	var total, fieldBytes int64
	for count := 0; ; count++ {
		part, e := reader.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, invalidImportForm()
		}
		if count >= 10002 {
			part.Close()
			return nil, invalidImportForm()
		}
		name := part.FormName()
		_, params, e := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if e != nil {
			part.Close()
			return nil, invalidImportForm()
		}
		_, isFile := params["filename"]
		if isFile {
			if (kind == "archive" && (name != "archive" || len(files) > 0)) || (kind == "directory" && name != "files") || len(files) >= filebrowser.ImportMaxEntries {
				part.Close()
				return nil, invalidImportForm()
			}
			file, e := os.CreateTemp(dir, "member-*")
			if e != nil {
				part.Close()
				return nil, e
			}
			n, e := io.Copy(file, &importFormReader{ctx: r.Context(), in: io.LimitReader(part, filebrowser.ImportMaxBytes-total+1)})
			closeErr := file.Close()
			part.Close()
			if e != nil {
				return nil, e
			}
			if closeErr != nil {
				return nil, closeErr
			}
			total += n
			if total > filebrowser.ImportMaxBytes {
				return nil, invalidImportForm()
			}
			local := file.Name()
			files = append(files, filebrowser.ImportMember{Size: n, Open: func() (io.ReadCloser, error) { return os.Open(local) }})
		} else {
			limit := int64(32768)
			if name != "paths" {
				limit = 256
			}
			value, e := io.ReadAll(io.LimitReader(part, limit+1))
			part.Close()
			fieldBytes += int64(len(value))
			fields[name]++
			if e != nil || int64(len(value)) > limit || fieldBytes > 8<<20 {
				return nil, invalidImportForm()
			}
			switch name {
			case "request_id":
				if fields[name] != 1 {
					return nil, invalidImportForm()
				}
				requestID = string(value)
			case "parent_id":
				if fields[name] != 1 || len(value) > 200 {
					return nil, invalidImportForm()
				}
				if len(value) > 0 {
					p := string(value)
					parentID = &p
				}
			case "paths":
				if kind != "directory" || len(paths) >= filebrowser.ImportMaxEntries {
					return nil, invalidImportForm()
				}
				paths = append(paths, string(value))
			default:
				return nil, invalidImportForm()
			}
		}
	}
	id, e := uuid.Parse(requestID)
	if e != nil {
		return nil, invalidImportForm()
	}
	requestID = id.String()
	if kind == "directory" {
		if len(files) == 0 || len(files) != len(paths) {
			return nil, invalidImportForm()
		}
		for i := range files {
			files[i].Path = paths[i]
		}
		staged.Batch, err = filebrowser.DirectoryImport(r.Context(), requestID, parentID, files)
	} else {
		if len(files) != 1 || len(paths) > 0 {
			return nil, invalidImportForm()
		}
		input, e := files[0].Open()
		if e != nil {
			return nil, e
		}
		staged.archive = input.(*os.File)
		staged.Batch, err = filebrowser.ArchiveImport(r.Context(), requestID, parentID, staged.archive, files[0].Size)
	}
	if err != nil {
		return nil, err
	}
	return staged, nil
}

type importFormReader struct {
	ctx context.Context
	in  io.Reader
}

func (r *importFormReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}
