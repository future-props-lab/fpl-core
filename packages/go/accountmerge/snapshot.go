package accountmerge

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func transientDesktopFile(name string) bool {
	for _, leaf := range []string{"SingletonSocket", "SingletonCookie", "SingletonLock"} {
		if name == filepath.Join("desktop", leaf) || name == filepath.Join("desktop-source", leaf) {
			return true
		}
	}
	return false
}

func fingerprint(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if transientDesktopFile(name) {
			return nil
		}
		fmt.Fprintf(h, "%q %t\n", name, d.IsDir())
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			if d.Type()&os.ModeSymlink == 0 {
				return errors.New("目录包含链接或设备文件")
			}
			if _, err := projectLinkTarget(root, path); err != nil {
				return err
			}
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		fileHash := sha256.New()
		_, err = io.Copy(fileHash, f)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		h.Write(fileHash.Sum(nil))
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (j *job) unchanged() error {
	for _, v := range []struct{ path, digest string }{{j.root, j.before}, {j.stage, j.after}} {
		got, err := fingerprint(v.path)
		if err != nil || got != v.digest {
			return errors.New("预览后数据发生变化，请重新预检")
		}
	}
	return nil
}
