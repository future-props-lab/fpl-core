package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// ApplyFileLibrary serializes source selection and native hierarchy CAS in the
// owner store. An existing checked legacy hierarchy is changed in place, never
// silently copied to a competing config or initialized by a write request.
func (s *Store) ApplyFileLibrary(ctx context.Context, change filebrowser.Change) (any, error) {
	var err error
	if change.Action == "create" {
		change.ID, err = newID()
		if err != nil {
			return nil, err
		}
	}
	var result any
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		cfg, err := readConfig(ctx, tx, "file_browser_metadata_v1", json.RawMessage(`null`))
		if err != nil {
			return err
		}
		path := filepath.Join(s.root, "file-library.sqlite3")
		_, legacyErr := os.Lstat(path)
		if legacyErr != nil && !os.IsNotExist(legacyErr) {
			return legacyErr
		}
		if cfg.Revision > 0 && legacyErr == nil {
			return fault.New(503, "library_corrupt", "文件层次存在两个持久来源，必须先显式迁入")
		}
		var original *protocol.Resource
		if change.Entity == "entries" {
			var raw string
			err := tx.QueryRowContext(ctx, "SELECT value FROM resources WHERE id=?", change.ID).Scan(&raw)
			if err == sql.ErrNoRows {
				return fault.New(404, "not_found", "文件不存在")
			}
			if err != nil {
				return err
			}
			var resource protocol.Resource
			if err := decodeLibraryJSON(raw, &resource); err != nil {
				return err
			}
			original = &resource
			hidden, err := readConfig(ctx, tx, "hidden_resources", json.RawMessage(`[]`))
			if err != nil {
				return err
			}
			var ids []string
			if err := json.Unmarshal(hidden.Value, &ids); err != nil {
				return err
			}
			if slices.Contains(ids, change.ID) {
				return fault.New(404, "not_found", "文件不存在")
			}
		}
		stamp := s.now().UTC().Format(time.RFC3339Nano)
		if legacyErr == nil {
			db, err := sqlite.Open(ctx, path, false)
			if err != nil {
				return err
			}
			defer db.Close()
			return sqlite.Transaction(ctx, db, func(legacy *sql.Tx) error {
				if err := checkLegacyFileLibrary(ctx, legacy); err != nil {
					return err
				}
				state, err := readLegacyLibrary(ctx, legacy)
				if err != nil {
					return err
				}
				result, err = filebrowser.Apply(&state, change, original, stamp)
				if err != nil {
					return err
				}
				return saveLegacyLibraryChange(ctx, legacy, state, change)
			})
		}
		state := libraryState{Folders: []protocol.LibraryFolder{}, Entries: map[string]libraryMetadata{}}
		if cfg.Revision > 0 {
			if err := decodeLibraryJSON(string(cfg.Value), &state); err != nil {
				return err
			}
		}
		result, err = filebrowser.Apply(&state, change, original, stamp)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO configs VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,value=excluded.value", "file_browser_metadata_v1", cfg.Revision+1, string(raw))
		return err
	})
	return result, err
}
