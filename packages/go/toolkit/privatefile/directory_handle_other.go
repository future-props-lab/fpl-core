//go:build !unix

package privatefile

import (
	"context"
	"fmt"
	"io"
	"os"
)

func openDirectory(string, []string, bool) (*Directory, error) {
	return nil, fmt.Errorf("此平台尚未提供安全的目录句柄")
}
func (d *Directory) open(string, int64) (*os.File, error) {
	return nil, fmt.Errorf("此平台尚未提供安全的目录句柄")
}
func (d *Directory) replace(context.Context, string, io.Reader, int64, func(*os.File) error) (int64, error) {
	return 0, fmt.Errorf("此平台尚未提供安全的目录句柄")
}
