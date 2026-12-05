// Package privatefile provides crash-safe, owner-only local records.
package privatefile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// CheckRoot requires explicit initialization. Missing storage never becomes an empty database.
func CheckRoot(root string) (string, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("数据目录不可用: %w", err)
	}
	if real != absolute {
		return "", fmt.Errorf("数据目录不能经过符号链接")
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("数据目录不存在")
	}
	if info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("数据目录必须仅当前用户可访问")
	}
	return real, nil
}

func Write(path string, data []byte) error {
	dir := filepath.Dir(path)
	if _, err := CheckRoot(dir); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("目标必须是普通文件")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(dir, ".incoming-*")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer os.Remove(temporary)
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func JSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return Write(path, append(data, '\n'))
}

func Read(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return nil, fmt.Errorf("私有文件类型、权限或长度无效")
	}
	return os.ReadFile(path)
}
