//go:build darwin

package privatefile

import "golang.org/x/sys/unix"

func renameDirectoryExclusive(source, target string) error {
	return unix.RenamexNp(source, target, unix.RENAME_EXCL)
}

func renameChildExclusive(fd int, source, target string) error {
	return unix.RenameatxNp(fd, source, fd, target, unix.RENAME_EXCL)
}
