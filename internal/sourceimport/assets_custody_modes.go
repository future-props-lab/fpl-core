package sourceimport

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const AssetsOriginalModeManifest = "manifest"
const AssetsOriginalModeStripWriteBitsV1 = "strip-write-bits-v1"

func originalModePolicy(value string) (string, error) {
	switch value {
	case "", AssetsOriginalModeManifest:
		return "", nil
	case AssetsOriginalModeStripWriteBitsV1:
		return value, nil
	}
	return "", assetsInvalid()
}

type custodyDirectory struct {
	file    *os.File
	version unix.Stat_t
}
type custodyOriginal struct {
	*credentialsHeld
	directories []custodyDirectory
}

func (h *custodyOriginal) verify() error {
	if h.credentialsHeld.verify() != nil {
		return assetsInvalid()
	}
	for _, dir := range h.directories {
		var now unix.Stat_t
		if unix.Fstat(int(dir.file.Fd()), &now) != nil || now.Mode&unix.S_IFMT != unix.S_IFDIR || now.Mode&0222 != 0 || !credentialsSameVersion(now, dir.version) {
			return assetsInvalid()
		}
	}
	return nil
}
func (h *custodyOriginal) Close() error {
	var err error
	if h.credentialsHeld != nil && h.file != nil {
		err = h.file.Close()
	}
	for _, dir := range h.directories {
		err = errors.Join(err, dir.file.Close())
	}
	return err
}

// NoFollow applies to each segment. Frozen-mode directory descriptors remain
// held until this original's delivery ends, so temporary chmod/rename/restore
// cannot disappear between the initial and final integrity checks.
func custodyOpenRelativeMode(root *os.File, relative string, readonly bool) (file *os.File, directories []custodyDirectory, resultErr error) {
	if relative == "" || filepath.IsAbs(relative) || filepath.ToSlash(filepath.Clean(relative)) != relative {
		return nil, nil, assetsInvalid()
	}
	parts := splitCustodyRelative(relative)
	if len(parts) == 0 {
		return nil, nil, assetsInvalid()
	}
	fd, err := unix.FcntlInt(root.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, nil, assetsInvalid()
	}
	good := false
	defer func() {
		if !good {
			if readonly {
				for _, d := range directories {
					d.file.Close()
				}
			} else {
				unix.Close(fd)
			}
		}
	}()
	holdDirectory := func(fd int) error {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0222 != 0 {
			return assetsInvalid()
		}
		directories = append(directories, custodyDirectory{os.NewFile(uintptr(fd), "private-frozen-directory"), st})
		return nil
	}
	if readonly {
		if err = holdDirectory(fd); err != nil {
			unix.Close(fd)
			return nil, nil, err
		}
	}
	for i, part := range parts {
		if !assetsSegment(part) {
			return nil, directories, assetsInvalid()
		}
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
		if i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, flags, 0)
		if err != nil {
			return nil, directories, assetsInvalid()
		}
		if !readonly {
			unix.Close(fd)
		}
		fd = next
		if readonly && i < len(parts)-1 {
			if err = holdDirectory(fd); err != nil {
				unix.Close(fd)
				return nil, directories, err
			}
		}
	}
	good = true
	return os.NewFile(uintptr(fd), "private-frozen-original"), directories, nil
}
