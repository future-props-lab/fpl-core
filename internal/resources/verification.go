package resources

import (
	"context"
	"io"
	"os"
)

const verifiedCapacity = 128

type fileRevision struct {
	Device, Inode                                      uint64
	Size                                               int64
	Mode                                               os.FileMode
	ModifiedSec, ModifiedNsec, ChangedSec, ChangedNsec int64
}
type verifiedFile struct {
	Revision fileRevision
	Access   uint64
}
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func sameFileVersion(a, b os.FileInfo) bool {
	if a == nil || b == nil || !os.SameFile(a, b) || a.Size() != b.Size() || a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime()) {
		return false
	}
	x, xok := fileRevisionOf(a)
	y, yok := fileRevisionOf(b)
	return !xok || !yok || x == y
}
func (l *Library) verifiedVersion(sha string, revision fileRevision) bool {
	l.verifiedMu.Lock()
	defer l.verifiedMu.Unlock()
	entry, ok := l.verified[sha]
	if !ok || entry.Revision != revision {
		return false
	}
	l.verifiedClock++
	entry.Access = l.verifiedClock
	l.verified[sha] = entry
	return true
}
func (l *Library) rememberVerified(sha string, revision fileRevision) {
	l.verifiedMu.Lock()
	defer l.verifiedMu.Unlock()
	if l.verified == nil {
		l.verified = map[string]verifiedFile{}
	}
	if _, exists := l.verified[sha]; !exists && len(l.verified) >= verifiedCapacity {
		var oldest string
		var access uint64
		for key, entry := range l.verified {
			if oldest == "" || entry.Access < access {
				oldest = key
				access = entry.Access
			}
		}
		delete(l.verified, oldest)
	}
	l.verifiedClock++
	l.verified[sha] = verifiedFile{Revision: revision, Access: l.verifiedClock}
}
