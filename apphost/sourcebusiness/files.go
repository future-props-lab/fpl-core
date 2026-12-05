// Package sourcebusiness reads an explicitly approved frozen provider database.
// Business schema, owner and reference rules belong to the caller.
package sourcebusiness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
)

type sourceHeld struct {
	f        *os.File
	info     os.FileInfo
	path     string
	database bool
}

func noLinks(path string) error {
	for p := path; ; p = filepath.Dir(p) {
		s, e := os.Lstat(p)
		if e != nil || s.Mode()&os.ModeSymlink != 0 {
			return ErrUnverified
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}
func noJournal(path string) error {
	for _, suffix := range []string{"-wal", "-journal", "-shm"} {
		s, e := os.Lstat(path + suffix)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !s.Mode().IsRegular() || s.Size() != 0 {
			return ErrUnverified
		}
	}
	return nil
}
func openSource(ev FileEvidence, database bool) (*sourceHeld, error) {
	if !filepath.IsAbs(ev.Path) || !digest(ev.SHA256) || ev.Bytes <= 0 || noLinks(ev.Path) != nil {
		return nil, ErrUnverified
	}
	f, e := os.OpenFile(ev.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrUnverified
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() != ev.Bytes {
		f.Close()
		return nil, ErrUnverified
	}
	h := &sourceHeld{f, st, ev.Path, database}
	if h.check() != nil {
		f.Close()
		return nil, ErrUnverified
	}
	return h, nil
}
func changeTime(st os.FileInfo) any {
	v := reflect.ValueOf(st.Sys())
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
func (h *sourceHeld) check() error {
	n, e := h.f.Stat()
	p, pe := os.Lstat(h.path)
	if e != nil || pe != nil || !p.Mode().IsRegular() || !os.SameFile(h.info, p) || !os.SameFile(h.info, n) || n.Size() != h.info.Size() || n.Mode() != h.info.Mode() || !n.ModTime().Equal(h.info.ModTime()) || changeTime(h.info) == nil || !reflect.DeepEqual(changeTime(h.info), changeTime(n)) || noLinks(h.path) != nil {
		return ErrUnverified
	}
	if h.database {
		return noJournal(h.path)
	}
	return nil
}

type sourceReader struct {
	ctx context.Context
	r   io.Reader
}

func (r sourceReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}
func (h *sourceHeld) copy(ctx context.Context, w io.Writer, ev FileEvidence) error {
	if h.check() != nil {
		return ErrUnverified
	}
	if _, e := h.f.Seek(0, 0); e != nil {
		return ErrUnverified
	}
	sum := sha256.New()
	n, e := io.CopyBuffer(io.MultiWriter(w, sum), io.LimitReader(sourceReader{ctx, h.f}, ev.Bytes+1), make([]byte, 128<<10))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e != nil || n != ev.Bytes || hex.EncodeToString(sum.Sum(nil)) != ev.SHA256 {
		return ErrUnverified
	}
	return h.check()
}

// Token walking rejects duplicate keys before any map can overwrite them. The
// bounded manifest is metadata only; no business JSON is decoded by this reader.
func uniqueJSON(d *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrUnverified
	}
	t, e := d.Token()
	if e != nil {
		return ErrUnverified
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			s, ok := k.(string)
			if e != nil || !ok || seen[s] {
				return ErrUnverified
			}
			seen[s] = true
			if uniqueJSON(d, depth+1) != nil {
				return ErrUnverified
			}
		}
		t, e = d.Token()
		if e != nil || t != json.Delim('}') {
			return ErrUnverified
		}
	case json.Delim('['):
		for d.More() {
			if uniqueJSON(d, depth+1) != nil {
				return ErrUnverified
			}
		}
		t, e = d.Token()
		if e != nil || t != json.Delim(']') {
			return ErrUnverified
		}
	}
	return nil
}
func decodeStrict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if uniqueJSON(d, 0) != nil {
		return ErrUnverified
	}
	if _, e := d.Token(); e != io.EOF {
		return ErrUnverified
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return ErrUnverified
	}
	return nil
}
