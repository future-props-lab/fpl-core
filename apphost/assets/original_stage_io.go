package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type originalStageReaderAt struct {
	ctx  context.Context
	file *os.File
}

func (r originalStageReaderAt) ReadAt(data []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.ReadAt(data, offset)
}

type originalStageCounter struct {
	reader io.Reader
	hash   hash.Hash
	count  int64
}

func (r *originalStageCounter) Read(data []byte) (int, error) {
	n, err := r.reader.Read(data)
	if n > 0 {
		_, _ = r.hash.Write(data[:n])
		r.count += int64(n)
	}
	return n, err
}
func sameOriginalIdentity(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Mode() == after.Mode() && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}
func sameOriginalVersion(before, after os.FileInfo) bool {
	return sameOriginalIdentity(before, after) && originalChangeTimeEqual(before, after)
}
func (p *PreparedOriginal) verifyOriginal(ctx context.Context, file *os.File) error {
	return p.verifyOriginalFile(ctx, file, true)
}
func (p *PreparedOriginal) verifyOriginalForRemoval(ctx context.Context, file *os.File) error {
	return p.verifyOriginalFile(ctx, file, false)
}
func (p *PreparedOriginal) verifyOriginalFile(ctx context.Context, file *os.File, strictPreparedVersion bool) error {
	before, err := file.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 || before.Size() != p.record.ByteSize || !sameOriginalIdentity(p.originalVersion, before) || strictPreparedVersion && !sameOriginalVersion(p.originalVersion, before) {
		return originalStageProblem("original_stage_changed", "准备的原件描述符版本已变化")
	}
	hash := sha256.New()
	read, err := io.CopyBuffer(hash, io.NewSectionReader(originalStageReaderAt{ctx, file}, 0, before.Size()), make([]byte, 64<<10))
	if err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if read != p.record.ByteSize || hex.EncodeToString(hash.Sum(nil)) != p.expectedSHA || !sameOriginalVersion(before, after) {
		return originalStageProblem("original_stage_changed", "准备的原件完整性未确认")
	}
	return ctx.Err()
}
func (p *PreparedOriginal) verifyCanonical(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	directory, err := privatefile.OpenDirectory(p.store.root, p.relativeScope, false)
	if err != nil {
		return err
	}
	defer directory.Close()
	file, err := directory.Open(p.record.StorageKey, p.record.ByteSize)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !sameOriginalVersion(p.originalVersion, info) {
		return originalStageProblem("original_stage_changed", "原件规范位置与独占描述符不一致")
	}
	return nil
}
