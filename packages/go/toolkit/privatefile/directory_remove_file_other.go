//go:build !unix

package privatefile

import (
	"context"
	"fmt"
	"os"
)

func (d *Directory) removeFile(context.Context, string, func(*os.File) error) error {
	return fmt.Errorf("此平台尚未提供安全的普通文件清理")
}
