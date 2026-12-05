// Package archiveio builds bounded verified archives without business or storage dependencies.
package archiveio

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type Member struct {
	Path      string
	Directory bool
	Bytes     int64
	SHA256    string
}
type Limits struct {
	Members   int
	Bytes     int64
	NameBytes int
}
type Copier func(context.Context, Member, io.Writer) error

// Build verifies each complete member in a private temporary file. An error or
// cancellation never exposes a partial archive as a successful output.
func Build(ctx context.Context, members []Member, limits Limits, copyMember Copier) (_ *os.File, err error) {
	if copyMember == nil || limits.Members < 0 || limits.Bytes < 0 || limits.NameBytes < 1 || len(members) > limits.Members {
		return nil, fault.New(413, "archive_capacity", "归档内容超出单次限制")
	}
	var total int64
	nameBytes := 0
	names := map[string]bool{}
	for _, member := range members {
		name := strings.TrimSuffix(member.Path, "/")
		nameBytes += len(member.Path)
		if name == "" || name == "." || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\\x00") || names[textutil.Fold(name)] || nameBytes > limits.NameBytes {
			return nil, fault.New(422, "archive_path_invalid", "归档成员路径无效")
		}
		names[textutil.Fold(name)] = true
		if member.Directory {
			if !strings.HasSuffix(member.Path, "/") || member.Bytes != 0 {
				return nil, fault.New(422, "archive_member_invalid", "归档目录回执无效")
			}
			continue
		}
		digest, e := hex.DecodeString(member.SHA256)
		if strings.HasSuffix(member.Path, "/") || len(digest) != sha256.Size || e != nil || member.Bytes < 0 || member.Bytes > limits.Bytes-total {
			return nil, fault.New(422, "archive_member_invalid", "归档原件回执无效")
		}
		total += member.Bytes
	}
	file, err := os.CreateTemp("", "fpl-verified-archive-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	archive := zip.NewWriter(file)
	defer func() {
		if err != nil {
			archive.Close()
		}
	}()
	for _, member := range members {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		header := &zip.FileHeader{Name: member.Path, Method: zip.Deflate}
		if member.Directory {
			header.SetMode(os.ModeDir | 0700)
		} else {
			header.SetMode(0600)
		}
		var target io.Writer
		target, err = archive.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if member.Directory {
			continue
		}
		hash := sha256.New()
		writer := &archiveWriter{ctx: ctx, out: io.MultiWriter(target, hash), remaining: member.Bytes}
		if err = copyMember(ctx, member, writer); err != nil {
			return nil, err
		}
		if writer.remaining != 0 || hex.EncodeToString(hash.Sum(nil)) != member.SHA256 {
			return nil, fault.New(503, "resource_receipt_mismatch", "归档原件内容校验失败")
		}
	}
	if err = archive.Close(); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return file, nil
}

type archiveWriter struct {
	ctx       context.Context
	out       io.Writer
	remaining int64
}

func (w *archiveWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > w.remaining {
		return 0, fault.New(503, "resource_receipt_mismatch", "归档原件大小不匹配")
	}
	n, err := w.out.Write(p)
	w.remaining -= int64(n)
	return n, err
}
