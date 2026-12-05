package custody

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"reflect"

	"github.com/future-props-lab/fpl-kit/mediafile"
)

// Read-only duplicate verification reuses the format validator and never
// writes another canonical file. Source descriptors retain their offset.
func verifySource(ctx context.Context, file *os.File, r ImportRequest) error {
	if file == nil {
		return invalid("原件描述符缺失")
	}
	before, err := file.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() != r.ByteSize {
		return invalid("原件类型或长度不符")
	}
	reader := readerAt{ctx, file}
	if _, err = mediafile.ValidateOriginalReader(ctx, r.Filename, r.MIME, reader, r.ByteSize, r.MaxBytes); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.NewSectionReader(reader, 0, r.ByteSize), make([]byte, 64<<10))
	if err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if n != r.ByteSize || hex.EncodeToString(h.Sum(nil)) != r.SHA256 || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) || !sameChangeTime(before, after) {
		return invalid("原件完整摘要或FD版本发生变化")
	}
	return ctx.Err()
}

type readerAt struct {
	ctx  context.Context
	file *os.File
}

func (r readerAt) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.ReadAt(p, offset)
}

// FileInfo.Sys differs by supported OS. Inspect only the change-time field,
// never access time (ordinary reads may update it). Missing support fails shut.
func sameChangeTime(a, b os.FileInfo) bool {
	x, y := reflect.ValueOf(a.Sys()), reflect.ValueOf(b.Sys())
	if x.Kind() != reflect.Pointer || y.Kind() != reflect.Pointer || x.IsNil() || y.IsNil() {
		return false
	}
	x, y = x.Elem(), y.Elem()
	if x.Type() != y.Type() || x.Kind() != reflect.Struct {
		return false
	}
	for _, field := range []string{"Ctimespec", "Ctim"} {
		p, q := x.FieldByName(field), y.FieldByName(field)
		if p.IsValid() && q.IsValid() && p.CanInterface() && q.CanInterface() {
			return reflect.DeepEqual(p.Interface(), q.Interface())
		}
	}
	return false
}
