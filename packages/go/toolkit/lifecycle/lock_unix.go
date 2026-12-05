//go:build darwin || linux

// Package lifecycle owns exclusive data access and graceful HTTP shutdown.
package lifecycle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type Lock struct {
	file *os.File
	once sync.Once
	err  error
}

func Acquire(root string) (*Lock, error) {
	return AcquireNamed(root, ".service.lock")
}

// AcquireNamed lets a provider preserve its historical lock filename during migration.
func AcquireNamed(root, name string) (*Lock, error) {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return nil, fmt.Errorf("锁文件名无效")
	}
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	path := filepath.Join(root, name)
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("数据目录已由其他实例使用: %w", err)
	}
	return &Lock{file: f}, nil
}

func (l *Lock) Close() error {
	l.once.Do(func() { l.err = l.file.Close() })
	return l.err
}

// Locked checks an existing service lock without creating/chmodding a file.
// A PID record alone never authorizes a stop or proves that a service is gone.
func Locked(root string) (bool, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return false, err
	}
	fd, err := syscall.Open(filepath.Join(root, ".service.lock"), syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer syscall.Close(fd)
	var info syscall.Stat_t
	if err = syscall.Fstat(fd, &info); err != nil {
		return false, err
	}
	if info.Mode&syscall.S_IFMT != syscall.S_IFREG || info.Mode&0077 != 0 {
		return false, fmt.Errorf("服务锁类型或权限无效")
	}
	err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, syscall.Flock(fd, syscall.LOCK_UN)
}
