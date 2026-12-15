package accountmerge

import "golang.org/x/sys/unix"

func exchange(a, b string) error {
	return unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
}
func cloneOriginal(src, dst string) error {
	in, e := unix.Open(src, unix.O_RDONLY, 0)
	if e != nil {
		return e
	}
	defer unix.Close(in)
	out, e := unix.Open(dst, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer unix.Close(out)
	return unix.IoctlFileClone(out, in)
}
