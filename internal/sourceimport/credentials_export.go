package sourceimport

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"golang.org/x/sys/unix"
)

// PrivateKeyFile owns exactly one explicitly exported file. Call Close after
// the CLI consumes it. Close refuses to unlink a replaced or modified file and
// reports that cleanup requires attention; it never deletes unknown contents.
// Unlink is not a promise of secure erase from filesystem snapshots/backups.
type PrivateKeyFile struct{ state *privateKeyFileState }
type privateKeyFileState struct {
	mu        sync.Mutex
	dir, file *os.File
	name      string
	version   unix.Stat_t
	closed    bool
	result    error
}

func (PrivateKeyFile) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private temporary source key file")
}
func (PrivateKeyFile) String() string               { return "private temporary source key file" }
func (PrivateKeyFile) GoString() string             { return "private temporary source key file" }
func (PrivateKeyFile) MarshalJSON() ([]byte, error) { return nil, credentialsError() }
func (PrivateKeyFile) MarshalText() ([]byte, error) { return nil, credentialsError() }

// WritePrivateKey has no default destination and never overwrites an existing
// path. The caller must explicitly choose a private directory and close the
// returned handle. Reading Credentials alone never exports a key.
func (c *Credentials) WritePrivateKey(path string) (*PrivateKeyFile, error) {
	if c == nil || c.state == nil {
		return nil, credentialsError()
	}
	c.state.mu.RLock()
	defer c.state.mu.RUnlock()
	if c.state.cipher == nil || len(c.state.key) == 0 {
		return nil, credentialsError()
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, credentialsError()
	}
	root := filepath.Dir(absolute)
	if _, err = privatefile.CheckRoot(root); err != nil {
		return nil, credentialsError()
	}
	dir, err := credentialsOpenPath(root)
	if err != nil {
		return nil, err
	}
	var ds unix.Stat_t
	if unix.Fstat(int(dir.Fd()), &ds) != nil || ds.Mode&unix.S_IFMT != unix.S_IFDIR || ds.Mode&0077 != 0 {
		dir.Close()
		return nil, credentialsError()
	}
	fd, err := unix.Openat(int(dir.Fd()), filepath.Base(absolute), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		dir.Close()
		return nil, credentialsError()
	}
	file := os.NewFile(uintptr(fd), "private-source-key-export")
	state := &privateKeyFileState{dir: dir, file: file, name: filepath.Base(absolute)}
	result := &PrivateKeyFile{state: state}
	// Capture ownership even on a partial write; cleanup is limited to this inode.
	err = file.Chmod(0600)
	if err == nil {
		_, err = file.Write(c.state.key)
	}
	if err == nil {
		err = file.Sync()
	}
	if err == nil {
		err = dir.Sync()
	}
	if unix.Fstat(fd, &state.version) != nil {
		file.Close()
		dir.Close()
		return nil, fmt.Errorf("来源密钥导出核验失败；私有目录需人工检查")
	}
	if err != nil {
		cleanup := result.Close()
		if cleanup != nil {
			return nil, cleanup
		}
		return nil, credentialsError()
	}
	return result, nil
}
func (p *PrivateKeyFile) Close() error {
	if p == nil || p.state == nil {
		return nil
	}
	s := p.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.result
	}
	s.closed = true
	defer s.file.Close()
	defer s.dir.Close()
	var path, current unix.Stat_t
	if unix.Fstat(int(s.file.Fd()), &current) != nil || unix.Fstatat(int(s.dir.Fd()), s.name, &path, unix.AT_SYMLINK_NOFOLLOW) != nil || !credentialsSameVersion(s.version, current) || !credentialsSameVersion(s.version, path) || path.Mode&unix.S_IFMT != unix.S_IFREG {
		s.result = fmt.Errorf("来源密钥导出文件已变化；保留未知内容，需检查私有目录")
		return s.result
	}
	if unix.Unlinkat(int(s.dir.Fd()), s.name, 0) != nil || s.dir.Sync() != nil {
		s.result = fmt.Errorf("来源密钥导出文件清理未完成；需检查私有目录")
	}
	return s.result
}
