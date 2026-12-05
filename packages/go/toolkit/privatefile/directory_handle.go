package privatefile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

var ErrNotRegular = errors.New("目标不是可读取的普通文件")
var ErrFileTooLarge = errors.New("文件超过读取上限")

// Directory holds a NOFOLLOW/CLOEXEC handle under an explicitly initialized
// private root. Relative directory swaps cannot redirect later file operations.
type Directory struct {
	file *os.File
	mu   sync.Mutex
}

func OpenDirectory(root, relative string, create bool) (*Directory, error) {
	root, parts, err := directoryArguments(root, relative)
	if err != nil {
		return nil, err
	}
	return openDirectory(root, parts, create)
}
func (d *Directory) Close() error             { return d.file.Close() }
func (d *Directory) Names() ([]string, error) { return d.file.Readdirnames(-1) }
func fileName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("文件名必须是单个相对路径段")
	}
	return nil
}

// Open rejects links, devices, FIFOs and files larger than the explicit limit.
// The caller owns the returned descriptor and must close it.
func (d *Directory) Open(name string, limit int64) (*os.File, error) {
	if err := fileName(name); err != nil {
		return nil, err
	}
	if limit < 0 {
		return nil, fmt.Errorf("读取上限无效")
	}
	return d.open(name, limit)
}

// Replace prepares and fsyncs bounded input, then locks the directory and calls
// check with the currently opened original (nil only when absent). The original
// handle belongs to this method. A failed check leaves the target untouched.
// Callers implement their own CAS/authorization in check; no business identity
// or expected version is inferred by this filesystem helper.
func (d *Directory) Replace(ctx context.Context, name string, input io.Reader, limit int64, check func(*os.File) error) (int64, error) {
	if err := fileName(name); err != nil {
		return 0, err
	}
	if limit < 0 || limit == 1<<63-1 || input == nil || check == nil {
		return 0, fmt.Errorf("写入边界或核验端口缺失")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.replace(ctx, name, input, limit, check)
}
