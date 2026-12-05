package speechinstall

import (
	"os"
	"syscall"
)

func sameVersion(a, b os.FileInfo) bool {
	if a == nil || b == nil || !a.Mode().IsRegular() || !b.Mode().IsRegular() || !os.SameFile(a, b) || a.Size() != b.Size() || a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime()) {
		return false
	}
	x, xok := a.Sys().(*syscall.Stat_t)
	y, yok := b.Sys().(*syscall.Stat_t)
	return xok && yok && x.Ctimespec == y.Ctimespec
}

func removalIdentityOf(info os.FileInfo) (removalIdentity, error) {
	if info == nil || !info.Mode().IsRegular() {
		return removalIdentity{}, problem("install_deletion_identity_invalid")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return removalIdentity{}, problem("install_deletion_identity_invalid")
	}
	return removalIdentity{uint64(stat.Dev), uint64(stat.Ino), info.Size(), info.ModTime().UnixNano(), stat.Ctimespec.Sec, stat.Ctimespec.Nsec, uint32(info.Mode().Perm())}, nil
}
