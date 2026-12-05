package privatefile

import (
	"context"
	"errors"
	"fmt"
	"os"
)

var ErrFileRemovalUnconfirmed = errors.New("文件清理未确认，隔离证据保留")

// RemoveFile removes one checked regular child of this held directory. check is
// called on the opened original and again after exclusive quarantine; each file
// is scoped to that call and closed on return. An absent child is idempotent.
// Symlinks/special files and identity changes are never deleted. Callers retain
// their business rollback/ownership evidence until this method confirms success.
func (d *Directory) RemoveFile(ctx context.Context, name string, check func(*os.File) error) error {
	if err := fileName(name); err != nil {
		return err
	}
	if ctx == nil || check == nil {
		return fmt.Errorf("文件清理需要上下文与核验端口")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.removeFile(ctx, name, check)
}
