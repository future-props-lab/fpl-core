package mediarender

import "os"

func sameVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && sameChangeTime(a, b)
}

// SameOriginalVersion compares two already-opened original versions, including
// platform ctime. It selects no file and conveys no access authority. Adapters
// can compare a fresh authorized FD against the first borrowed FD's baseline.
func SameOriginalVersion(a, b os.FileInfo) bool { return sameVersion(a, b) }
