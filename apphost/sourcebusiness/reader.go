package sourcebusiness

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	_ "modernc.org/sqlite"
)

var ErrUnverified = errors.New("来源快照读取未确认；不得据此发布业务数据")

type FileEvidence struct {
	Path   string
	Bytes  int64
	SHA256 string
}

// Contract is fixed in the owning provider's code, never selected by an HTTP
// request. It describes files, not a business schema or account permission.
type Contract struct {
	Provider, SourceRevision, DatabasePath string
	MaximumBytes                           int64
}
type Request struct {
	SnapshotRoot       string
	Manifest, Database FileEvidence
	TempDir            string
}
type Summary struct {
	Provider, SourceRevision, ManifestSHA256, DatabaseSHA256, DatabasePath string
	DatabaseBytes                                                          int64
}
type Binding struct {
	summary Summary
	active  *atomic.Bool
}

func (b Binding) Validate() error {
	if b.active == nil || !b.active.Load() {
		return ErrUnverified
	}
	return nil
}
func (b Binding) Summary() Summary {
	if b.Validate() != nil {
		return Summary{}
	}
	return b.summary
}
func (Binding) MarshalJSON() ([]byte, error) { return nil, ErrUnverified }
func (Binding) Format(s fmt.State, _ rune) {
	io.WriteString(s, "sourcebusiness.Binding(private callback evidence)")
}

type Reader struct{ Contract Contract }

func digest(s string) bool {
	raw, e := hex.DecodeString(s)
	return e == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}
func overlap(a, b string) bool {
	rel, e := filepath.Rel(a, b)
	return e != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func (r Reader) validate(q Request) error {
	c := r.Contract
	if c.Provider == "" || len(c.Provider) > 80 || len(c.SourceRevision) != 40 || c.MaximumBytes <= 0 || c.MaximumBytes > 1<<40 || !filepath.IsLocal(c.DatabasePath) || filepath.ToSlash(filepath.Clean(c.DatabasePath)) != c.DatabasePath || strings.Contains(c.DatabasePath, "\\") {
		return ErrUnverified
	}
	if raw, e := hex.DecodeString(c.SourceRevision); e != nil || len(raw) != 20 || hex.EncodeToString(raw) != c.SourceRevision {
		return ErrUnverified
	}
	for _, p := range []string{q.SnapshotRoot, q.TempDir, q.Manifest.Path, q.Database.Path} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || noLinks(p) != nil {
			return ErrUnverified
		}
	}
	st, e := os.Stat(q.SnapshotRoot)
	if e != nil || !st.IsDir() {
		return ErrUnverified
	}
	if q.Database.Path != filepath.Join(q.SnapshotRoot, filepath.FromSlash(c.DatabasePath)) || q.Database.Bytes <= 0 || q.Database.Bytes > c.MaximumBytes || q.Manifest.Bytes <= 0 || q.Manifest.Bytes > 64<<20 || !digest(q.Manifest.SHA256) || !digest(q.Database.SHA256) || overlap(q.SnapshotRoot, q.TempDir) || overlap(q.TempDir, q.SnapshotRoot) {
		return ErrUnverified
	}
	if _, e = privatefile.CheckRoot(q.TempDir); e != nil {
		return ErrUnverified
	}
	return nil
}

func manifestMatches(ctx context.Context, h *sourceHeld, c Contract, q Request) error {
	var raw bytes.Buffer
	if e := h.copy(ctx, &raw, q.Manifest); e != nil {
		return e
	}
	var m struct {
		Files map[string]struct {
			Bytes  int64  `json:"bytes"`
			SHA256 string `json:"sha256"`
			Mode   uint32 `json:"mode"`
		} `json:"files"`
		Symlinks map[string]string `json:"symlinks"`
	}
	if decodeStrict(raw.Bytes(), &m) != nil {
		return ErrUnverified
	}
	entry, ok := m.Files[c.DatabasePath]
	if !ok || entry.SHA256 != q.Database.SHA256 || entry.Bytes != q.Database.Bytes || entry.Mode&0170000 != 0 || entry.Mode&0077 != 0 {
		return ErrUnverified
	}
	for p := c.DatabasePath; p != "."; p = filepath.ToSlash(filepath.Dir(p)) {
		if _, ok = m.Symlinks[p]; ok {
			return ErrUnverified
		}
	}
	return nil
}

// WithVerifiedDatabase copies one approved original to a private, read-only
// scratch FD, never opens Source with SQLite, and rechecks its frozen evidence
// after the callback. A callback result is provisional until this method returns
// nil. Nothing stages a business root or grants execution/activation authority.
func (r Reader) WithVerifiedDatabase(ctx context.Context, q Request, read func(*sql.DB, Binding) error) (resultErr error) {
	if read == nil || r.validate(q) != nil {
		return ErrUnverified
	}
	manifest, e := openSource(q.Manifest, false)
	if e != nil {
		return e
	}
	defer manifest.f.Close()
	if e = manifestMatches(ctx, manifest, r.Contract, q); e != nil {
		return e
	}
	source, e := openSource(q.Database, true)
	if e != nil {
		return e
	}
	defer source.f.Close()
	parent, e := os.OpenRoot(q.TempDir)
	if e != nil {
		return ErrUnverified
	}
	defer parent.Close()
	name := ".business-read-" + rand.Text()
	if e = parent.Mkdir(name, 0700); e != nil {
		return ErrUnverified
	}
	// Cleanup stays anchored to the original private parent even if its pathname
	// is replaced; no caller-supplied tree is recursively removed.
	defer func() { resultErr = errors.Join(resultErr, parent.RemoveAll(name)) }()
	root, e := parent.OpenRoot(name)
	if e != nil {
		return ErrUnverified
	}
	defer root.Close()
	f, e := root.OpenFile("database.sqlite3", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return ErrUnverified
	}
	defer f.Close()
	if e = source.copy(ctx, f, q.Database); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return ErrUnverified
	}
	if e = f.Chmod(0400); e != nil {
		return ErrUnverified
	}
	before, e := f.Stat()
	if e != nil {
		return ErrUnverified
	}
	// SQLite binds the held scratch descriptor, not a second pathname lookup.
	// immutable/query_only prohibit journals and writes to that private copy.
	u := url.URL{Scheme: "file", Path: fmt.Sprintf("/dev/fd/%d", f.Fd())}
	values := u.Query()
	values.Set("mode", "ro")
	values.Set("immutable", "1")
	values.Add("_pragma", "query_only(1)")
	values.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = values.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return ErrUnverified
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	defer func() { resultErr = errors.Join(resultErr, db.Close()) }()
	if e = db.PingContext(ctx); e != nil {
		return ErrUnverified
	}
	active := &atomic.Bool{}
	active.Store(true)
	defer active.Store(false)
	bound := Binding{Summary{r.Contract.Provider, r.Contract.SourceRevision, q.Manifest.SHA256, q.Database.SHA256, r.Contract.DatabasePath, q.Database.Bytes}, active}
	e = read(db, bound)
	active.Store(false)
	if e != nil {
		return e
	}
	after, e := f.Stat()
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) || changeTime(before) == nil || !sameTime(before, after) {
		return ErrUnverified
	}
	if e = source.check(); e != nil {
		return e
	}
	if e = manifestMatches(ctx, manifest, r.Contract, q); e != nil {
		return e
	}
	return ctx.Err()
}

func sameTime(a, b os.FileInfo) bool { return reflect.DeepEqual(changeTime(a), changeTime(b)) }
