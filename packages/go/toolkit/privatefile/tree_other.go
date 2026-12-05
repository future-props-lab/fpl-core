//go:build !unix

package privatefile

import "fmt"

func directoryExists(root string, parts []string) (bool, error) {
	return false, fmt.Errorf("此平台未提供不跟随链接的目录检查")
}
func removeDirectory(root string, parts []string) error {
	return fmt.Errorf("此平台未提供不跟随链接的目录清理")
}
