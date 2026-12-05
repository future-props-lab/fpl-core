// Package sourcearchive preserves private, complete migration facts. An archive
// proves byte custody, never account/application activation or execution rights.
package sourcearchive

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"golang.org/x/sys/unix"
)

var ErrPending = errors.New("private Assets archive has incomplete evidence; explicit maintenance is required")
var ErrInvalid = errors.New("private Assets archive binding or bytes are invalid")

const maxManifest = 1 << 20
const maxFrame = 64 << 20
const maxArchive int64 = 8 << 30
const markerName = "sourcearchive.json"
const magic = "FPL-ASSETS-FACTS\x00\x01"

type marker struct {
	Version int    `json:"version"`
	Service string `json:"service"`
	ID      string `json:"id"`
}
type tableProof struct {
	Name         []byte `json:"name"`
	Known        bool   `json:"known"`
	ExpectedRows int    `json:"expected_rows"`
	Rows         int    `json:"rows"`
	SchemaSHA256 string `json:"schema_sha256"`
}
type counts struct{ Known, Unknown, Global, Unclassified int }
type manifest struct {
	Version int                               `json:"version"`
	Key     string                            `json:"key"`
	Binding sourceimport.AssetsArchiveBinding `json:"binding"`
	Bytes   int64                             `json:"bytes"`
	SHA256  string                            `json:"sha256"`
	Counts  counts                            `json:"owners"`
	Tables  []tableProof                      `json:"tables"`
}

// Receipt is a custody proof only. FirstPlanSHA256/OriginOwnerSHA256 retain the
// first writer's provenance even when another owner's live plan reuses it.
type Receipt struct {
	Key               string                               `json:"key"`
	Source            sourceimport.AssetsSourceFingerprint `json:"source"`
	Scope             string                               `json:"scope"`
	FirstPlanSHA256   string                               `json:"first_plan_sha256"`
	OriginOwnerSHA256 string                               `json:"origin_owner_sha256"`
	ManifestSHA256    string                               `json:"manifest_sha256"`
	FactsSHA256       string                               `json:"facts_sha256"`
	Bytes             int64                                `json:"bytes"`
	Tables, Rows      int
}

func (r Receipt) Format(f fmt.State, _ rune) {
	io.WriteString(f, "sourcearchive.Receipt(private custody proof)")
}

type Store struct {
	mu                                  sync.Mutex
	path                                string
	root                                *os.Root
	archives                            *os.Root
	directory                           *privatefile.Directory
	lock                                *lifecycle.Lock
	rootInfo, archivesInfo, intentsInfo os.FileInfo
	closed                              bool
	// Tests inject failures after real bytes were fsynced. Not a public port.
	checkpoint func(string) error
}

func randomID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func sourceKey(b sourceimport.AssetsArchiveBinding) string {
	raw, _ := json.Marshal(struct {
		Version int
		Scope   string
		Source  sourceimport.AssetsSourceFingerprint
	}{1, b.Scope, b.Source})
	return digest(raw)
}
func validHash(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func validBinding(b sourceimport.AssetsArchiveBinding) bool {
	return b.Scope == sourceimport.AssetsArchiveScope && b.Tables > 0 && b.Tables <= 256 && b.Rows >= 0 && b.Rows <= 500000 && validHash(b.PlanSHA256) && b.OriginOwnerID != "" && b.Source.Revision != "" && validHash(b.Source.AssetsSHA256) && validHash(b.Source.IdentitySHA256) && validHash(b.Source.ManifestSHA256)
}
func syncRoot(r *os.Root) error {
	f, e := r.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func exclusiveJSON(ctx context.Context, r *os.Root, name string, v any) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if len(raw) > maxManifest {
		return ErrInvalid
	}
	f, e := r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	return syncRoot(r)
}

// Initialize publishes a new private component; existing directories (including
// empty ones) are never adopted. Failed private preparation is retained.
func Initialize(ctx context.Context, path string) (*Store, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	parent := filepath.Dir(absolute)
	if _, e = privatefile.CheckRoot(parent); e != nil {
		return nil, e
	}
	if _, e = os.Lstat(absolute); !os.IsNotExist(e) {
		return nil, ErrInvalid
	}
	p, e := os.OpenRoot(parent)
	if e != nil {
		return nil, e
	}
	defer p.Close()
	temp := ".sourcearchive-init-" + randomID()
	if e = p.Mkdir(temp, 0700); e != nil {
		return nil, e
	}
	r, e := p.OpenRoot(temp)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if e = r.Mkdir("archives", 0700); e != nil {
		return nil, e
	}
	if e = r.Mkdir("intents", 0700); e != nil {
		return nil, e
	}
	if e = exclusiveJSON(ctx, r, markerName, marker{1, "private-assets-sourcearchive", randomID()}); e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	if e = privatefile.PublishDirectory(filepath.Join(parent, temp), absolute); e != nil {
		return nil, e
	}
	return Open(ctx, absolute)
}
func readJSON(r *os.Root, name string, out any) error {
	f, e := r.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	var before unix.Stat_t
	if unix.Fstat(int(f.Fd()), &before) != nil {
		return ErrInvalid
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > maxManifest {
		return ErrInvalid
	}
	raw, e := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if e != nil || len(raw) > maxManifest {
		return ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil {
		return ErrInvalid
	}
	if dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	canonical, e := json.Marshal(out)
	if e != nil || !bytes.Equal(raw, canonical) {
		return ErrInvalid
	}
	var after unix.Stat_t
	current, ce := r.Lstat(name)
	if unix.Fstat(int(f.Fd()), &after) != nil || !sameVersion(before, after) || ce != nil || !os.SameFile(info, current) {
		return ErrInvalid
	}
	return nil
}
func sameVersion(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
func child(r *os.Root, name string) (*os.Root, os.FileInfo, error) {
	before, e := r.Lstat(name)
	if e != nil {
		return nil, nil, e
	}
	if !before.IsDir() || before.Mode().Perm() != 0700 {
		return nil, nil, ErrInvalid
	}
	c, e := r.OpenRoot(name)
	if e != nil {
		return nil, nil, e
	}
	after, e := c.Stat(".")
	if e != nil || !os.SameFile(before, after) {
		c.Close()
		return nil, nil, ErrInvalid
	}
	return c, after, nil
}
func Open(ctx context.Context, path string) (*Store, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	path, e := privatefile.CheckRoot(path)
	if e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(path)
	if e != nil {
		return nil, e
	}
	fail := func(err error) (*Store, error) { r.Close(); return nil, err }
	var m marker
	if e = readJSON(r, markerName, &m); e != nil {
		return fail(e)
	}
	if m.Version != 1 || m.Service != "private-assets-sourcearchive" || len(m.ID) != 32 {
		return fail(ErrInvalid)
	}
	a, ai, e := child(r, "archives")
	if e != nil {
		return fail(e)
	}
	i, ii, e := child(r, "intents")
	if e != nil {
		a.Close()
		return fail(e)
	}
	i.Close()
	lock, e := lifecycle.AcquireNamed(path, ".sourcearchive.lock")
	if e != nil {
		a.Close()
		return fail(e)
	}
	d, e := privatefile.OpenDirectory(path, "archives", false)
	if e != nil {
		lock.Close()
		a.Close()
		return fail(e)
	}
	ri, e := r.Stat(".")
	if e != nil {
		d.Close()
		lock.Close()
		a.Close()
		return fail(e)
	}
	s := &Store{path: path, root: r, archives: a, directory: d, lock: lock, rootInfo: ri, archivesInfo: ai, intentsInfo: ii}
	if e = s.check(); e != nil {
		s.Close()
		return nil, e
	}
	return s, nil
}
func (s *Store) check() error {
	if s.closed {
		return os.ErrClosed
	}
	now, e := os.Lstat(s.path)
	if e != nil || !os.SameFile(s.rootInfo, now) || now.Mode().Perm() != 0700 {
		return ErrInvalid
	}
	now, e = s.root.Lstat("archives")
	if e != nil || !os.SameFile(s.archivesInfo, now) || now.Mode().Perm() != 0700 {
		return ErrInvalid
	}
	now, e = s.root.Lstat("intents")
	if e != nil || !os.SameFile(s.intentsInfo, now) || now.Mode().Perm() != 0700 {
		return ErrInvalid
	}
	return nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.directory.Close(), s.archives.Close(), s.root.Close(), s.lock.Close())
}
func (s *Store) step(phase string) error {
	if s.checkpoint != nil {
		return s.checkpoint(phase)
	}
	return nil
}
