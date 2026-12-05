//go:build linux

package privatefile

import "golang.org/x/sys/unix"

func renameDirectoryExclusive(source, target string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE)
}

func renameChildExclusive(fd int, source, target string) error {
	return unix.Renameat2(fd, source, fd, target, unix.RENAME_NOREPLACE)
}
