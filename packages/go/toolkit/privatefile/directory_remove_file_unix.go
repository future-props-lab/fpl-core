//go:build unix

package privatefile

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

func (d *Directory) removeFile(ctx context.Context, name string, check func(*os.File) error) error {
	fd := int(d.file.Fd())
	if err := directoryLock(ctx, fd); err != nil {
		return err
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	if err := ctx.Err(); err != nil {
		return err
	}
	original, err := d.Open(name, math.MaxInt64)
	if errors.Is(err, os.ErrNotExist) {
		return unix.Fsync(fd)
	}
	if err != nil {
		return err
	}
	defer original.Close()
	before, err := original.Stat()
	if err != nil {
		return err
	}
	if err = check(original); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	quarantine := ".fpl-remove-" + rand.Text()
	if err = renameChildExclusive(fd, name, quarantine); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return errors.Join(ErrFileRemovalUnconfirmed, err)
		}
		return err
	}
	restore := func(cause error) error {
		// Never overwrite a newly-created original name. Failure keeps the random
		// quarantine entry for explicit recovery rather than deleting unknown bytes.
		restoration := renameChildExclusive(fd, quarantine, name)
		syncErr := unix.Fsync(fd)
		return errors.Join(ErrFileRemovalUnconfirmed, cause, restoration, syncErr)
	}
	moved, err := d.Open(quarantine, math.MaxInt64)
	if err != nil {
		return restore(err)
	}
	defer moved.Close()
	after, err := moved.Stat()
	if err != nil {
		return restore(err)
	}
	if !os.SameFile(before, after) {
		return restore(fmt.Errorf("清理目标在隔离前被替换"))
	}
	if err = check(moved); err != nil {
		return restore(err)
	}
	if err = ctx.Err(); err != nil {
		return restore(err)
	}
	// The callback may have exposed another cooperative replacement. Reopen the
	// random quarantine name and compare its descriptor, rather than unlinking a
	// later replacement based solely on the original descriptor's check.
	latest, err := d.Open(quarantine, math.MaxInt64)
	if err != nil {
		return restore(err)
	}
	defer latest.Close()
	current, err := latest.Stat()
	if err != nil {
		return restore(err)
	}
	verified, err := moved.Stat()
	if err != nil {
		return restore(err)
	}
	if !os.SameFile(before, current) || !os.SameFile(verified, current) || verified.Size() != current.Size() || verified.Mode() != current.Mode() || !verified.ModTime().Equal(current.ModTime()) {
		return restore(fmt.Errorf("隔离文件在核验期间被替换"))
	}
	if err = unix.Unlinkat(fd, quarantine, 0); err != nil {
		return restore(err)
	}
	return unix.Fsync(fd)
}
