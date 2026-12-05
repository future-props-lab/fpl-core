//go:build unix

package privatefile

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func openDirectory(root string, parts []string, create bool) (*Directory, error) {
	fd, err := unix.Open(root, privateDirectoryFlags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		if create {
			err = unix.Mkdirat(fd, part, 0700)
			if err != nil && !errors.Is(err, unix.EEXIST) {
				unix.Close(fd)
				return nil, err
			}
			if err == nil {
				if err = unix.Fsync(fd); err != nil {
					unix.Close(fd)
					return nil, err
				}
			}
		}
		next, err := unix.Openat(fd, part, privateDirectoryFlags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return &Directory{file: os.NewFile(uintptr(fd), "private-rooted-directory")}, nil
}
func (d *Directory) open(name string, limit int64) (*os.File, error) {
	fd, err := unix.Openat(int(d.file.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, ErrNotRegular
		}
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "private-rooted-file")
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		f.Close()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, ErrNotRegular
		}
		return nil, ErrFileTooLarge
	}
	return f, nil
}
func (d *Directory) replace(ctx context.Context, name string, input io.Reader, limit int64, check func(*os.File) error) (int64, error) {
	fd := int(d.file.Fd())
	temporary := ".fpl-incoming-" + rand.Text()
	outFD, err := unix.Openat(fd, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return 0, err
	}
	out := os.NewFile(uintptr(outFD), "private-prepared-file")
	defer out.Close()
	defer unix.Unlinkat(fd, temporary, 0)
	n, err := io.Copy(out, io.LimitReader(directoryContextReader{ctx, input}, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, fmt.Errorf("文件超过写入上限")
	}
	if err = out.Sync(); err != nil {
		return n, err
	}
	if err = directoryLock(ctx, fd); err != nil {
		return n, err
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	if err = ctx.Err(); err != nil {
		return n, err
	}
	prior, err := d.Open(name, limit)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return n, err
	}
	if prior != nil {
		defer prior.Close()
	}
	if err = check(prior); err != nil {
		return n, err
	}
	if err = ctx.Err(); err != nil {
		return n, err
	}
	if err = unix.Renameat(fd, temporary, fd, name); err != nil {
		return n, err
	}
	return n, unix.Fsync(fd)
}
func directoryLock(ctx context.Context, fd int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

type directoryContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r directoryContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
