//go:build !unix

package privatefile

import (
	"context"
	"fmt"
)

func (d *Directory) child(string, bool) (*Directory, error) {
	return nil, fmt.Errorf("此平台尚未提供安全的目录句柄")
}
func (d *Directory) publishChild(context.Context, string, string, func() error) error {
	return fmt.Errorf("此平台尚未提供安全的目录发布")
}
func (d *Directory) removeChild(context.Context, string) error {
	return fmt.Errorf("此平台尚未提供安全的目录清理")
}
