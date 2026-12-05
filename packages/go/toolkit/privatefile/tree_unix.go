//go:build unix

package privatefile

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const privateDirectoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func parentDirectory(root string, parts []string) (int, bool, error) {
	fd, err := unix.Open(root, privateDirectoryFlags, 0)
	if err != nil {
		return -1, false, err
	}
	for _, part := range parts {
		next, err := unix.Openat(fd, part, privateDirectoryFlags, 0)
		unix.Close(fd)
		if errors.Is(err, unix.ENOENT) {
			return -1, false, nil
		}
		if err != nil {
			return -1, false, fmt.Errorf("目录组件不安全或不可读: %w", err)
		}
		fd = next
	}
	return fd, true, nil
}
func directoryExists(root string, parts []string) (bool, error) {
	fd, exists, err := parentDirectory(root, parts)
	if exists {
		unix.Close(fd)
	}
	return exists, err
}
func removeDirectory(root string, parts []string) error {
	parent, exists, err := parentDirectory(root, parts[:len(parts)-1])
	if err != nil || !exists {
		return err
	}
	defer unix.Close(parent)
	name := parts[len(parts)-1]
	fd, err := unix.Openat(parent, name, privateDirectoryFlags, 0)
	if errors.Is(err, unix.ENOENT) {
		return unix.Fsync(parent)
	}
	if err != nil {
		return fmt.Errorf("目标目录不安全或不可读: %w", err)
	}
	if err = clearDirectory(fd); err != nil {
		return err
	}
	err = unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
	if err == nil || errors.Is(err, unix.ENOENT) {
		return unix.Fsync(parent)
	}
	return err
}

// clearDirectory owns fd. Every recursive child is opened relative to its
// already-held parent with NOFOLLOW/CLOEXEC; directory swaps cannot redirect
// recursion through a symlink, and CLI children never inherit these handles.
func clearDirectory(fd int) error {
	file := os.NewFile(uintptr(fd), "private-directory")
	defer file.Close()
	for {
		names, readErr := file.Readdirnames(128)
		for _, name := range names {
			var info unix.Stat_t
			err := unix.Fstatat(fd, name, &info, unix.AT_SYMLINK_NOFOLLOW)
			if errors.Is(err, unix.ENOENT) {
				continue
			}
			if err != nil {
				return err
			}
			if info.Mode&unix.S_IFMT == unix.S_IFDIR {
				child, err := unix.Openat(fd, name, privateDirectoryFlags, 0)
				if errors.Is(err, unix.ENOENT) {
					continue
				}
				if err != nil {
					return err
				}
				if err = clearDirectory(child); err != nil {
					return err
				}
				err = unix.Unlinkat(fd, name, unix.AT_REMOVEDIR)
				if err != nil && !errors.Is(err, unix.ENOENT) {
					return err
				}
			} else {
				if err = unix.Unlinkat(fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return unix.Fsync(fd)
		}
		if readErr != nil {
			return readErr
		}
	}
}
