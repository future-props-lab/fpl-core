package sourceimport

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"golang.org/x/sys/unix"
)

// Only this capability retains the owned, immutable SQLite copies. Copies of a
// Snapshot and its Plans share revocation. No original asset is ever opened.
type assetsDiskStore struct {
	mu       sync.RWMutex
	dir      string
	dirFile  *os.File
	dirInfo  os.FileInfo
	handle   *privatefile.Directory
	files    []*credentialsHeld
	evidence []AssetsFileEvidence
	dbs      []*sql.DB
	closed   bool
	closeErr error
}

func assetsRetainDisk(dir string, dbs []*sql.DB, evidence []AssetsFileEvidence, files []*credentialsHeld) (*assetsDiskStore, error) {
	d := &assetsDiskStore{dir: dir, dbs: dbs, evidence: evidence, files: files}
	var err error
	d.dirFile, err = credentialsOpenPath(dir)
	if err != nil {
		return nil, assetsInvalid()
	}
	d.dirInfo, err = d.dirFile.Stat()
	if err != nil || !d.dirInfo.IsDir() || d.dirInfo.Mode().Perm() != 0700 {
		d.dirFile.Close()
		return nil, assetsInvalid()
	}
	d.handle, err = privatefile.OpenDirectory(filepath.Dir(dir), filepath.Base(dir), false)
	if err != nil {
		d.dirFile.Close()
		return nil, assetsInvalid()
	}
	if d.verify() != nil {
		d.handle.Close()
		d.dirFile.Close()
		return nil, assetsInvalid()
	}
	return d, nil
}

// Caller holds the capability read or write lock. Ctime and the held FD bind
// reads to the verified copy even if another process replaces a path.
func (d *assetsDiskStore) verify() error {
	if d == nil || d.closed {
		return assetsInvalid()
	}
	f, err := credentialsOpenPath(d.dir)
	if err != nil {
		return assetsInvalid()
	}
	info, err := f.Stat()
	f.Close()
	if err != nil || !os.SameFile(d.dirInfo, info) || info.Mode().Perm() != 0700 {
		return assetsInvalid()
	}
	for _, h := range d.files {
		if h.version.Mode&0777 != 0600 || h.verify() != nil || assetsNoJournal(h.path) != nil {
			return assetsInvalid()
		}
	}
	return nil
}

// Close revokes every dependent Plan. If an owned file or directory was changed,
// cleanup refuses to delete the replacement and returns a generic error. It is
// idempotent, including failures; no source or target database is touched.
func (s AssetsSnapshot) Close() error {
	if s.state == nil || s.state.disk == nil {
		return nil
	}
	d := s.state.disk
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.close()
}
func (d *assetsDiskStore) close() error {
	if d.closed {
		return d.closeErr
	}
	valid := d.verify() == nil
	d.closed = true
	for _, db := range d.dbs {
		if db.Close() != nil {
			valid = false
		}
	}
	defer d.dirFile.Close()
	defer d.handle.Close()
	defer func() {
		for _, h := range d.files {
			h.file.Close()
		}
	}()
	if !valid {
		d.closeErr = assetsInvalid()
		return d.closeErr
	}
	for i, h := range d.files {
		e := d.evidence[i]
		err := d.handle.RemoveFile(context.Background(), filepath.Base(h.path), func(f *os.File) error {
			var st unix.Stat_t
			if unix.Fstat(int(f.Fd()), &st) != nil || st.Dev != h.version.Dev || st.Ino != h.version.Ino || st.Mode != h.version.Mode || st.Size != h.version.Size || st.Mtim != h.version.Mtim {
				return assetsInvalid()
			}
			// Rename into RemoveFile's quarantine may change ctime. Rehash only
			// this private DB to verify content before deletion; never originals.
			digest := sha256.New()
			n, err := io.Copy(digest, io.NewSectionReader(f, 0, e.Bytes+1))
			if err != nil || n != e.Bytes || hex.EncodeToString(digest.Sum(nil)) != e.SHA256 {
				return assetsInvalid()
			}
			return nil
		})
		if err != nil {
			d.closeErr = assetsInvalid()
			return d.closeErr
		}
	}
	// Remove only the empty owned directory. Never recursively remove unknown
	// replacements or entries. Files were removed through the held directory.
	f, err := credentialsOpenPath(d.dir)
	if err != nil {
		d.closeErr = assetsInvalid()
		return d.closeErr
	}
	info, err := f.Stat()
	f.Close()
	if err != nil || !os.SameFile(d.dirInfo, info) || os.Remove(d.dir) != nil {
		d.closeErr = assetsInvalid()
	}
	return d.closeErr
}

// Relationship indexes retain only short routing keys, never opaque JSON or
// history payloads. Every original value remains in the private source DB.
var assetsIndexColumns = map[string]bool{
	"id": true, "owner_user_id": true, "service_id": true, "reference_set_id": true,
	"intent_id": true, "asset_id": true, "operation_id": true, "folder_id": true,
	"parent_id": true, "byte_size": true, "storage_version": true, "storage_key": true,
	"project_id": true, "galgame_project_id": true, "video_editor_project_id": true,
	"motion_compositor_project_id": true,
}

func assetsCompactFact(f assetsFact, known bool, budget *int) (assetsFact, error) {
	out := assetsFact{Table: f.Table, RowID: f.RowID, SHA256: f.SHA256, Cells: map[string]assetsCell{}}
	*budget += 320 + len(f.Table)
	for k, c := range f.Cells {
		if !known || !(assetsIndexColumns[k] || f.Table == "_fpl_service_schema") {
			continue
		}
		if len(c.Value) > assetsMaxIndexFieldBytes {
			return assetsFact{}, assetsInvalid()
		}
		*budget += 256 + len(k) + len(c.Value)
		if *budget > assetsMaxTotalCellBytes {
			return assetsFact{}, assetsInvalid()
		}
		out.Cells[k] = c
	}
	if *budget > assetsMaxTotalCellBytes {
		return assetsFact{}, assetsInvalid()
	}
	return out, nil
}

// eachFact streams a single table. Caller holds disk.mu; payloads are valid only
// during visit and must not be retained by the planner. Hashes must match the
// full typed-value scan made at snapshot creation.
func (s *assetsSnapshotState) eachFact(ctx context.Context, table string, visit func(assetsFact) error) error {
	v, ok := s.tables[table]
	if !ok {
		return assetsInvalid()
	}
	counts := map[string]int{}
	for _, r := range v.Rows {
		counts[r.SHA256]++
	}
	n, total, cells := 0, 0, 0
	err := assetsScanFacts(ctx, s.disk.dbs[1], table, v.Columns, &n, &total, &cells, func(f assetsFact) error {
		if counts[f.SHA256] <= 0 {
			return assetsInvalid()
		}
		counts[f.SHA256]--
		return visit(f)
	})
	if err != nil {
		return err
	}
	for _, n := range counts {
		if n != 0 {
			return assetsInvalid()
		}
	}
	return nil
}
