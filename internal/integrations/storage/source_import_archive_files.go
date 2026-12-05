package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func openSourceMaintenanceRoot(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrSourceIntegrations
	}
	if _, e := privatefile.CheckRoot(path); e != nil {
		return nil, ErrSourceIntegrations
	}
	before, e := os.Lstat(path)
	if e != nil {
		return nil, ErrSourceIntegrations
	}
	r, e := os.OpenRoot(path)
	if e != nil {
		return nil, ErrSourceIntegrations
	}
	after, e := r.Stat(".")
	if e != nil || !os.SameFile(before, after) || !after.IsDir() || after.Mode().Perm() != 0700 {
		r.Close()
		return nil, ErrSourceIntegrations
	}
	return r, nil
}
func sourceMaintenanceRootCurrent(root *os.Root, path string) error {
	if _, e := privatefile.CheckRoot(path); e != nil {
		return ErrSourceIntegrations
	}
	a, e := root.Stat(".")
	b, be := os.Lstat(path)
	if e != nil || be != nil || !os.SameFile(a, b) || !a.IsDir() || a.Mode().Perm() != 0700 || b.Mode().Perm() != 0700 {
		return ErrSourceIntegrations
	}
	return nil
}
func sourceMaintenanceChild(root *os.Root, name string) (*os.Root, error) {
	a, e := root.Lstat(name)
	if e != nil || !a.IsDir() || a.Mode().Perm() != 0700 {
		return nil, ErrSourceIntegrations
	}
	r, e := root.OpenRoot(name)
	if e != nil {
		return nil, ErrSourceIntegrations
	}
	b, e := r.Stat(".")
	if e != nil || !os.SameFile(a, b) {
		r.Close()
		return nil, ErrSourceIntegrations
	}
	return r, nil
}
func sourceMaintenanceCreate(root *os.Root, name string) (*os.File, error) {
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, ErrSourceIntegrations
	}
	return f, nil
}
func sourceMaintenanceSync(root *os.Root) error {
	f, e := root.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func sourceMaintenanceWriteExclusive(root *os.Root, name string, raw []byte) error {
	f, e := sourceMaintenanceCreate(root, name)
	if e != nil {
		return e
	}
	n, e := f.Write(raw)
	if e == nil && n != len(raw) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = f.Sync()
	}
	closed := f.Close()
	if e != nil {
		return e
	}
	if closed != nil {
		return closed
	}
	return sourceMaintenanceSync(root)
}
func sourceMaintenanceOpen(root *os.Root, name string, max int64) (*os.File, error) {
	f, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrSourceIntegrations
	}
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Mode().Perm() != 0600 || s.Size() < 1 || s.Size() > max {
		f.Close()
		return nil, ErrSourceIntegrations
	}
	return f, nil
}
func sourceMaintenanceSameVersion(a, b os.FileInfo) bool {
	change := func(s os.FileInfo) any {
		v := reflect.ValueOf(s.Sys())
		if v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		for _, name := range []string{"Ctimespec", "Ctim"} {
			f := v.FieldByName(name)
			if f.IsValid() {
				return f.Interface()
			}
		}
		return nil
	}
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && change(a) != nil && reflect.DeepEqual(change(a), change(b))
}
func sourceMaintenanceCheckFile(root *os.Root, name string, f *os.File, before os.FileInfo, max int64) error {
	a, e := f.Stat()
	if e != nil || !sourceMaintenanceSameVersion(before, a) {
		return ErrSourceIntegrations
	}
	again, e := sourceMaintenanceOpen(root, name, max)
	if e != nil {
		return e
	}
	defer again.Close()
	b, e := again.Stat()
	if e != nil || !sourceMaintenanceSameVersion(before, b) {
		return ErrSourceIntegrations
	}
	return nil
}
func readSourceMaintenanceArchive(ctx context.Context, root *os.Root, cipher sourceArchiveCipher, scope SourceMaintenanceScope) (sourceMaintenanceManifest, string, error) {
	var m sourceMaintenanceManifest
	intent, err := sourceMaintenanceOpen(root, "intent.json", 1<<20)
	if err != nil {
		return m, "", err
	}
	defer intent.Close()
	intentBefore, err := intent.Stat()
	if err != nil {
		return m, "", err
	}
	intentRaw, err := io.ReadAll(io.NewSectionReader(intent, 0, (1<<20)+1))
	if err != nil {
		return m, "", err
	}
	expected, _ := jsonio.Bytes(struct {
		Version   int
		Source    SourceMaintenanceEvidence
		KeyDomain string
	}{1, scope.Source, scope.KeyDomain})
	if !bytes.Equal(intentRaw, expected) || sourceMaintenanceCheckFile(root, "intent.json", intent, intentBefore, 1<<20) != nil {
		return m, "", ErrSourceIntegrations
	}
	f, e := sourceMaintenanceOpen(root, "receipt.json", 1<<20)
	if e != nil {
		return m, "", e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return m, "", e
	}
	raw, e := io.ReadAll(io.NewSectionReader(f, 0, (1<<20)+1))
	if e != nil {
		return m, "", e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF {
		return m, "", ErrSourceIntegrations
	}
	canonical, e := jsonio.Bytes(m)
	if e != nil || !bytes.Equal(raw, canonical) || m.Version != 1 || m.Source != scope.Source || m.KeyDomain != scope.KeyDomain || !sourceImportSHA(m.CipherSHA256) || !sourceImportSHA(m.PlainSHA256) || m.Bytes <= int64(len(sourceArchiveMagic)) || m.Bytes > sourceArchiveMaximum || m.Frames <= 0 || len(m.Tables) == 0 || len(m.Tables) > 1024 {
		return m, "", ErrSourceIntegrations
	}
	if e = sourceMaintenanceCheckFile(root, "receipt.json", f, before, 1<<20); e != nil {
		return m, "", e
	}
	data, e := sourceMaintenanceOpen(root, "facts.enc", sourceArchiveMaximum)
	if e != nil {
		return m, "", e
	}
	defer data.Close()
	dataBefore, e := data.Stat()
	if e != nil || dataBefore.Size() != m.Bytes {
		return m, "", ErrSourceIntegrations
	}
	if e = verifySourceTypedArchive(ctx, data, cipher, m); e != nil {
		return m, "", e
	}
	if e = sourceMaintenanceCheckFile(root, "facts.enc", data, dataBefore, sourceArchiveMaximum); e != nil {
		return m, "", e
	}
	return m, sourceImportHash(raw), nil
}
