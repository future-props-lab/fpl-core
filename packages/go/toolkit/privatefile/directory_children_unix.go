//go:build unix

package privatefile

import (
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func (d *Directory) child(name string, create bool) (*Directory, error) {
	fd := int(d.file.Fd())
	if create {
		err := unix.Mkdirat(fd, name, 0700)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
		if err == nil {
			if err = unix.Fsync(fd); err != nil {
				return nil, err
			}
		}
	}
	next, err := unix.Openat(fd, name, privateDirectoryFlags, 0)
	if err != nil {
		return nil, err
	}
	return &Directory{file: os.NewFile(uintptr(next), "private-child-directory")}, nil
}
func (d *Directory) publishChild(ctx context.Context, source, target string, check func() error) error {
	fd := int(d.file.Fd())
	if err := directoryLock(ctx, fd); err != nil {
		return err
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	child, err := d.child(source, false)
	if err != nil {
		return err
	}
	defer child.Close()
	before, err := child.file.Stat()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = renameChildExclusive(fd, source, target); err != nil {
		return err
	}
	published, err := d.child(target, false)
	if err != nil {
		return err
	}
	defer published.Close()
	after, err := published.file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) {
		return fmt.Errorf("待发布目录在准备期间被替换，未确认发布成功")
	}
	return unix.Fsync(fd)
}
func (d *Directory) removeChild(ctx context.Context, name string) error {
	fd := int(d.file.Fd())
	if err := directoryLock(ctx, fd); err != nil {
		return err
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	if err := ctx.Err(); err != nil {
		return err
	}
	child, err := unix.Openat(fd, name, privateDirectoryFlags, 0)
	if errors.Is(err, unix.ENOENT) {
		return unix.Fsync(fd)
	}
	if err != nil {
		return err
	}
	if err = clearDirectory(child); err != nil {
		return err
	}
	if err = unix.Unlinkat(fd, name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return unix.Fsync(fd)
}
