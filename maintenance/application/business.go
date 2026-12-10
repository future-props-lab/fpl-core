// Package application provides stopped filesystem mechanics for provider-owned
// source migration. Providers supply their schema, reference and history rules.
package application

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

var ErrUnconfirmed = errors.New("应用来源装配未确认")

type Failure struct {
	Phase string
	Cause error
}

func (e *Failure) Error() string { return "来源装配未确认：" + e.Phase }
func (e *Failure) Unwrap() error { return e.Cause }

type Contract struct {
	Application, Service, Revision, DatabasePath string
	Migrations                                   []sqlite.Migration
}
type BusinessReceipt struct {
	Version                                                                                      int
	State, Application, Instance, Owner, ManifestSHA256, SourceSHA256, TargetSHA256, EmptySHA256 string
	SourceBytes, TargetBytes, EmptyBytes                                                         int64
	History                                                                                      sourcebusiness.TreeArchiveReceipt
}

func valid(c Contract) bool {
	return c.Application != "" && c.Service != "" && len(c.Migrations) > 0 && len(c.Revision) == 40 && c.DatabasePath == ".runtime/independent-services/targets/"+c.Service+"/service.db"
}
func hash(raw []byte) string { v := sha256.Sum256(raw); return hex.EncodeToString(v[:]) }
func decode(raw []byte, out any) error {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return ErrUnconfirmed
	}
	var rest any
	if d.Decode(&rest) != io.EOF {
		return ErrUnconfirmed
	}
	return nil
}
func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
func hashFile(ctx context.Context, path string) (sourcebusiness.FileEvidence, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return sourcebusiness.FileEvidence{}, ErrUnconfirmed
	}
	for p := path; ; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			return sourcebusiness.FileEvidence{}, ErrUnconfirmed
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		st, e := os.Lstat(path + suffix)
		if !os.IsNotExist(e) && (e != nil || !st.Mode().IsRegular() || st.Size() != 0) {
			return sourcebusiness.FileEvidence{}, ErrUnconfirmed
		}
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return sourcebusiness.FileEvidence{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return sourcebusiness.FileEvidence{}, ErrUnconfirmed
	}
	h := sha256.New()
	n, e := io.Copy(h, contextReader{ctx, io.NewSectionReader(f, 0, st.Size()+1)})
	if e != nil {
		return sourcebusiness.FileEvidence{}, e
	}
	now, e := f.Stat()
	named, ne := os.Lstat(path)
	if e != nil || ne != nil || !os.SameFile(st, now) || !os.SameFile(st, named) || st.Size() != n || now.Size() != n || st.Mode() != now.Mode() || !st.ModTime().Equal(now.ModTime()) {
		return sourcebusiness.FileEvidence{}, ErrUnconfirmed
	}
	return sourcebusiness.FileEvidence{Path: path, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}
func copyFile(ctx context.Context, source sourcebusiness.FileEvidence, target string) error {
	before, e := hashFile(ctx, source.Path)
	if e != nil || before != source {
		return ErrUnconfirmed
	}
	f, e := os.OpenFile(source.Path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	out, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer out.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, h), io.LimitReader(contextReader{ctx, f}, source.Bytes+1))
	if e != nil || n != source.Bytes || hex.EncodeToString(h.Sum(nil)) != source.SHA256 {
		return ErrUnconfirmed
	}
	if e = out.Sync(); e != nil {
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	after, e := hashFile(ctx, source.Path)
	if e != nil || after != source {
		return ErrUnconfirmed
	}
	return syncDir(filepath.Dir(target))
}
func syncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func readBusiness(root string) (BusinessReceipt, error) {
	var r BusinessReceipt
	raw, e := privatefile.Read(filepath.Join(root, "source-business.json"), 32<<10)
	if e != nil {
		return r, e
	}
	e = decode(raw, &r)
	return r, e
}
func openDB(ctx context.Context, path string) (*sql.DB, error) { return sqlite.Open(ctx, path, false) }

// Stage never adopts a populated target. The original empty database and the
// full provider source tree are retained before the exact upgraded DB is swapped.
func Stage(ctx context.Context, c Contract, q sourcebusiness.Request, root, owner string, verify func(context.Context, *sql.DB) error) (out BusinessReceipt, resultErr error) {
	phase := "stopped_binding"
	defer func() {
		if resultErr != nil {
			resultErr = &Failure{phase, resultErr}
		}
	}()
	if !valid(c) || verify == nil || q.Database.Path != filepath.Join(q.SnapshotRoot, filepath.FromSlash(c.DatabasePath)) {
		return out, ErrUnconfirmed
	}
	err := apphost.WithPausedInstallation(ctx, root, c.Application, func(bound apphost.PausedInstallation) error {
		if bound.AccountID != owner {
			return ErrUnconfirmed
		}
		phase = "preserve_history"
		history, e := sourcebusiness.PreserveTree(ctx, sourcebusiness.TreeContract{Provider: c.Application + "-history", SourceRevision: c.Revision, RootRelative: filepath.ToSlash(filepath.Dir(c.DatabasePath)), Exclude: []string{".service.lock"}, MaximumFiles: 100000, MaximumBytes: 64 << 30, MaximumFileBytes: 16 << 30}, sourcebusiness.TreeRequest{SnapshotRoot: q.SnapshotRoot, Manifest: q.Manifest, Destination: filepath.Join(root, "source-history")})
		if e != nil {
			return e
		}
		target := filepath.Join(root, c.Service, "service.db")
		phase = "business_receipt"
		r, e := readBusiness(root)
		if os.IsNotExist(e) {
			phase = "empty_target"
			empty, e := hashFile(ctx, target)
			if e != nil {
				return e
			}
			db, e := openDB(ctx, target)
			if e != nil {
				return e
			}
			rows, e := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='_fpl_service_schema'`)
			if e != nil {
				db.Close()
				return e
			}
			names := []string{}
			for rows.Next() {
				var name string
				if rows.Scan(&name) != nil {
					rows.Close()
					db.Close()
					return ErrUnconfirmed
				}
				names = append(names, name)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				db.Close()
				return e
			}
			for _, name := range names {
				var n int
				if db.QueryRowContext(ctx, `SELECT count(*) FROM "`+strings.ReplaceAll(name, `"`, `""`)+`"`).Scan(&n) != nil || n != 0 {
					db.Close()
					return ErrUnconfirmed
				}
			}
			if e = db.Close(); e != nil {
				return e
			}
			// Preparing artifacts are new files; failed preparations remain evidence.
			temp, e := os.MkdirTemp(root, ".source-business-")
			if e != nil {
				return e
			}
			prepared := filepath.Join(temp, "service.db")
			original := q.Database
			original.Path = filepath.Join(root, "source-history/files/service.db")
			if e = copyFile(ctx, original, prepared); e != nil {
				return e
			}
			db, e = openDB(ctx, prepared)
			if e != nil {
				return e
			}
			phase = "upgrade_source_copy"
			e = sqlite.Apply(ctx, db, c.Service, c.Migrations)
			if e == nil {
				phase = "provider_history_preflight"
				e = verify(ctx, db)
			}
			if e == nil {
				_, e = db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
			}
			e = errors.Join(e, db.Close())
			if e != nil {
				return e
			}
			staged, e := hashFile(ctx, prepared)
			if e != nil {
				return e
			}
			r = BusinessReceipt{Version: 1, State: "preparing", Application: c.Application, Instance: bound.Instance, Owner: owner, ManifestSHA256: q.Manifest.SHA256, SourceSHA256: q.Database.SHA256, SourceBytes: q.Database.Bytes, TargetSHA256: staged.SHA256, TargetBytes: staged.Bytes, EmptySHA256: empty.SHA256, EmptyBytes: empty.Bytes, History: history}
			// The complete prepared filename is fixed by a private durable intent.
			if e = privatefile.JSON(filepath.Join(root, "source-business-prepared.json"), staged); e != nil {
				return e
			}
			if e = bound.Check(ctx); e != nil {
				return e
			}
			if e = privatefile.JSON(filepath.Join(root, "source-business.json"), r); e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		if r.Version != 1 || r.Application != c.Application || r.Instance != bound.Instance || r.Owner != owner || r.ManifestSHA256 != q.Manifest.SHA256 || r.SourceSHA256 != q.Database.SHA256 || r.SourceBytes != q.Database.Bytes || !same(r.History, history) || (r.State != "preparing" && r.State != "business_staged") {
			return ErrUnconfirmed
		}
		phase = "install_business"
		current, e := hashFile(ctx, target)
		if e != nil {
			return e
		}
		if current.SHA256 != r.EmptySHA256 && current.SHA256 != r.TargetSHA256 {
			return ErrUnconfirmed
		}
		backup := filepath.Join(root, "source-empty-business.db")
		if _, e = os.Lstat(backup); os.IsNotExist(e) {
			if current.SHA256 != r.EmptySHA256 {
				return ErrUnconfirmed
			}
			if e = copyFile(ctx, current, backup); e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		saved, e := hashFile(ctx, backup)
		if e != nil || saved.SHA256 != r.EmptySHA256 || saved.Bytes != r.EmptyBytes {
			return ErrUnconfirmed
		}
		if current.SHA256 == r.EmptySHA256 {
			raw, e := privatefile.Read(filepath.Join(root, "source-business-prepared.json"), 16<<10)
			var prepared sourcebusiness.FileEvidence
			if e != nil || decode(raw, &prepared) != nil || prepared.SHA256 != r.TargetSHA256 || prepared.Bytes != r.TargetBytes || !strings.HasPrefix(prepared.Path, root+string(filepath.Separator)) {
				return ErrUnconfirmed
			}
			name := filepath.Join(root, c.Service, ".source-business-install-"+r.TargetSHA256)
			if _, e = os.Lstat(name); os.IsNotExist(e) {
				if e = copyFile(ctx, prepared, name); e != nil {
					return e
				}
			} else if e != nil {
				return e
			}
			ready, e := hashFile(ctx, name)
			if e != nil || ready.SHA256 != r.TargetSHA256 {
				return ErrUnconfirmed
			}
			if e = bound.Check(ctx); e != nil {
				return e
			}
			now, e := hashFile(ctx, target)
			if e != nil || now != current {
				return ErrUnconfirmed
			}
			if e = os.Rename(name, target); e != nil {
				return e
			}
			if e = syncDir(filepath.Dir(target)); e != nil {
				return e
			}
		}
		installed, e := hashFile(ctx, target)
		if e != nil || installed.SHA256 != r.TargetSHA256 || installed.Bytes != r.TargetBytes {
			return ErrUnconfirmed
		}
		if e = bound.Check(ctx); e != nil {
			return e
		}
		r.State = "business_staged"
		if e = privatefile.JSON(filepath.Join(root, "source-business.json"), r); e != nil {
			return e
		}
		out = r
		return nil
	})
	return out, err
}
