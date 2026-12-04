package resources

import (
	"os"
	"syscall"
)

func openImmutableFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
func fileRevisionOf(info os.FileInfo) (fileRevision, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileRevision{}, false
	}
	return fileRevision{Device: uint64(stat.Dev), Inode: stat.Ino, Size: info.Size(), Mode: info.Mode(), ModifiedSec: stat.Mtimespec.Sec, ModifiedNsec: stat.Mtimespec.Nsec, ChangedSec: stat.Ctimespec.Sec, ChangedNsec: stat.Ctimespec.Nsec}, true
}
