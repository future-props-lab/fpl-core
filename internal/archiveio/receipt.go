package archiveio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Receive stages and verifies a complete bounded transfer before downstream
// headers are sent. The caller owns closing and removing the private result.
func Receive(ctx context.Context, source io.Reader, size int64, digest string, limit int64) (_ *os.File, err error) {
	want, e := hex.DecodeString(digest)
	if e != nil || len(want) != sha256.Size || size < 0 || size > limit {
		return nil, fault.New(503, "invalid_archive_receipt", "归档传输回执无效")
	}
	file, err := os.CreateTemp("", "fpl-archive-transfer-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	hash := sha256.New()
	writer := &archiveWriter{ctx: ctx, out: io.MultiWriter(file, hash), remaining: size}
	if _, err = io.Copy(writer, io.LimitReader(source, size+1)); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if writer.remaining != 0 || hex.EncodeToString(hash.Sum(nil)) != digest {
		return nil, fault.New(503, "invalid_archive_receipt", "归档传输内容校验失败")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return file, nil
}

// Digest leaves the completed seekable archive at its beginning.
func Digest(ctx context.Context, file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	buffer := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		hash.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
