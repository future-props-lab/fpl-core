package filebrowser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"path"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

const ImportMaxBytes int64 = 256 << 20
const ImportMaxEntries = 5000

type ImportMember struct {
	Path      string
	Directory bool
	Size      int64
	SHA256    string
	Open      func() (io.ReadCloser, error)
}
type ImportBatch struct {
	RequestID   string
	ParentID    *string
	Fingerprint string
	Members     []ImportMember
}
type ImportEntry struct {
	Path     string
	Original protocol.Resource
}
type ImportCommit struct {
	Batch   ImportBatch
	Entries []ImportEntry
}
type ImportRepository interface {
	BeginLibraryImport(context.Context, ImportBatch) (protocol.LibraryImportStatus, error)
	CompleteLibraryImport(context.Context, ImportCommit) (protocol.LibraryImportResult, error)
}
type ImportResources interface {
	Put(context.Context, io.Reader, string, string, string, string) (protocol.Resource, error)
}
type ImportService struct {
	Repository ImportRepository
	Resources  ImportResources
	Authorize  func(context.Context) error
}

func importInvalid() error {
	return fault.New(422, "invalid_import", "导入内容或相对路径无效")
}
func ImportPath(value string) (string, error) {
	if value == "" || strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\\\x00") {
		return "", importInvalid()
	}
	parts := strings.Split(strings.TrimRight(value, "/"), "/")
	if len(parts) > 32 {
		return "", importInvalid()
	}
	for i, p := range parts {
		if p == "" || p == "." || p == ".." || strings.Contains(p, ":") {
			return "", importInvalid()
		}
		n, err := validName(p)
		if err != nil {
			return "", err
		}
		parts[i] = n
	}
	return strings.Join(parts, "/"), nil
}

// ImportID preserves the original Python UUID5 identities across retries and restarts.
func ImportID(requestID, kind, name string) string {
	id, _ := uuid.Parse(requestID)
	return uuid.NewSHA1(id, []byte(kind+":"+name)).String()
}
func ValidateImport(batch ImportBatch) error {
	id, err := uuid.Parse(batch.RequestID)
	if err != nil || id.String() != batch.RequestID || len(batch.Members) > ImportMaxEntries {
		return importInvalid()
	}
	digest, e := hex.DecodeString(batch.Fingerprint)
	if e != nil || len(digest) != sha256.Size {
		return importInvalid()
	}
	if batch.ParentID != nil && (*batch.ParentID == "" || len(*batch.ParentID) > 200) {
		return importInvalid()
	}
	var total int64
	seen, all := map[string]bool{}, map[string]bool{}
	for _, m := range batch.Members {
		p, e := ImportPath(m.Path)
		if e != nil || p != m.Path {
			return importInvalid()
		}
		key := foldImport(p)
		if _, ok := seen[key]; ok {
			return importInvalid()
		}
		seen[key] = m.Directory
		all[key] = true
		if !m.Directory {
			h, e := hex.DecodeString(m.SHA256)
			if m.Size < 0 || m.Size > ImportMaxBytes-total || e != nil || len(h) != sha256.Size || m.Open == nil {
				return importInvalid()
			}
			total += m.Size
		}
	}
	for _, m := range batch.Members {
		for p := path.Dir(m.Path); p != "."; p = path.Dir(p) {
			key := foldImport(p)
			if directory, ok := seen[key]; ok && !directory {
				return importInvalid()
			}
			all[key] = true
			if len(all) > ImportMaxEntries {
				return fault.New(413, "import_capacity", "包含父目录后单次最多导入 5000 项")
			}
		}
	}
	if len(all) > ImportMaxEntries {
		return fault.New(413, "import_capacity", "包含父目录后单次最多导入 5000 项、合计 256 MiB")
	}
	return nil
}
func (s ImportService) Run(ctx context.Context, batch ImportBatch) (protocol.LibraryImportResult, error) {
	var empty protocol.LibraryImportResult
	if err := ValidateImport(batch); err != nil {
		return empty, err
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.Authorize != nil {
			return s.Authorize(ctx)
		}
		return nil
	}
	if err := check(); err != nil {
		return empty, err
	}
	status, err := s.Repository.BeginLibraryImport(ctx, batch)
	if err != nil {
		return empty, err
	}
	if status.Result != nil {
		return *status.Result, nil
	}
	commit := ImportCommit{Batch: batch, Entries: []ImportEntry{}}
	for _, member := range batch.Members {
		if member.Directory {
			continue
		}
		if err := check(); err != nil {
			return empty, err
		}
		input, err := member.Open()
		if err != nil {
			return empty, err
		}
		media := strings.Split(mime.TypeByExtension(path.Ext(member.Path)), ";")[0]
		if media == "" {
			media = "application/octet-stream"
		}
		original, err := s.Resources.Put(ctx, &importReader{ctx: ctx, in: io.LimitReader(input, member.Size+1)}, path.Base(member.Path), media, "core", ImportID(batch.RequestID, "file", member.Path))
		closeErr := input.Close()
		if err != nil {
			return empty, err
		}
		if closeErr != nil {
			return empty, closeErr
		}
		if original.ByteSize != member.Size || original.SHA256 != member.SHA256 {
			return empty, fault.New(409, "import_content_changed", "导入文件内容在读取期间发生改变")
		}
		commit.Entries = append(commit.Entries, ImportEntry{member.Path, original})
	}
	if err := check(); err != nil {
		return empty, err
	}
	return s.Repository.CompleteLibraryImport(ctx, commit)
}

type importReader struct {
	ctx context.Context
	in  io.Reader
}

func (r *importReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}
