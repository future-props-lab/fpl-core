package filebrowser

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"strings"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/textutil"
)

type ResourceCopier func(context.Context, protocol.Resource, io.Writer) error

// BuildArchive never exposes a partial ZIP. Both HTTP adapters inject their
// public/owned content port; local storage paths never become archive members.
func BuildArchive(ctx context.Context, plan protocol.LibraryExportPlan, copyResource ResourceCopier) (_ *os.File, err error) {
	if copyResource == nil || len(plan.Members) > 5000 {
		return nil, fault.New(413, "archive_capacity", "归档内容超出单次限制")
	}
	var total int64
	names := map[string]bool{}
	nameBytes := 0
	for _, member := range plan.Members {
		name := strings.TrimSuffix(member.Path, "/")
		nameBytes += len(member.Path)
		if name == "" || name == "." || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\\x00") || names[textutil.Fold(name)] || nameBytes > 1<<20 {
			return nil, fault.New(422, "archive_path_invalid", "归档成员路径无效")
		}
		names[textutil.Fold(name)] = true
		if member.Original == nil {
			if !strings.HasSuffix(member.Path, "/") {
				return nil, fault.New(422, "archive_member_invalid", "归档目录回执无效")
			}
			continue
		}
		original := *member.Original
		digest, e := hex.DecodeString(original.SHA256)
		if strings.HasSuffix(member.Path, "/") || member.ID != original.ID || len(digest) != sha256.Size || e != nil || original.ByteSize < 0 || original.ByteSize > 256<<20 || total > (256<<20)-original.ByteSize {
			return nil, fault.New(422, "archive_member_invalid", "归档原件回执无效")
		}
		total += original.ByteSize
	}
	file, err := os.CreateTemp("", "fpl-library-export-*")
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
	for _, member := range plan.Members {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		header := &zip.FileHeader{Name: member.Path, Method: zip.Deflate}
		if member.Original == nil {
			header.SetMode(os.ModeDir | 0700)
		} else {
			header.SetMode(0600)
		}
		var target io.Writer
		target, err = archive.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if member.Original == nil {
			continue
		}
		hash := sha256.New()
		writer := &archiveWriter{ctx: ctx, out: io.MultiWriter(target, hash), remaining: member.Original.ByteSize}
		if err = copyResource(ctx, *member.Original, writer); err != nil {
			return nil, err
		}
		if writer.remaining != 0 || hex.EncodeToString(hash.Sum(nil)) != member.Original.SHA256 {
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
