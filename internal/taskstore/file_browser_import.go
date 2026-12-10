package taskstore

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type importReceipt struct {
	Fingerprint string                        `json:"fingerprint"`
	ParentID    *string                       `json:"parent_id"`
	Status      string                        `json:"status"`
	Result      *protocol.LibraryImportResult `json:"result,omitempty"`
}

func importKey(id string) (string, error) {
	u, err := uuid.Parse(id)
	if err != nil {
		return "", fault.New(422, "validation", "导入请求标识无效")
	}
	return "library-import:" + u.String(), nil
}
func readImportReceipt(cfg Config) (importReceipt, error) {
	var out importReceipt
	if err := json.Unmarshal(cfg.Value, &out); err != nil || len(out.Fingerprint) != 64 || (out.Status != "running" && out.Status != "completed") || (out.Status == "completed") != (out.Result != nil) {
		return out, fault.New(503, "import_receipt_corrupt", "导入回执不可读，未自动重建")
	}
	if digest, err := hex.DecodeString(out.Fingerprint); err != nil || len(digest) != 32 {
		return out, fault.New(503, "import_receipt_corrupt", "导入回执摘要无效")
	}
	if out.Result != nil {
		id, err := uuid.Parse(out.Result.RequestID)
		if err != nil || id.String() != out.Result.RequestID || out.Result.Files < 0 || out.Result.Folders < 0 || out.Result.Files+out.Result.Folders > filebrowser.ImportMaxEntries {
			return out, fault.New(503, "import_receipt_corrupt", "导入完成回执无效")
		}
	}
	return out, nil
}
func checkImportReceipt(cfg Config, b filebrowser.ImportBatch) (importReceipt, error) {
	out, err := readImportReceipt(cfg)
	if err != nil {
		return out, err
	}
	if out.Fingerprint != b.Fingerprint || !reflect.DeepEqual(out.ParentID, b.ParentID) || (out.Result != nil && out.Result.RequestID != b.RequestID) {
		return out, fault.New(409, "idempotency_conflict", "导入回执与文件内容或目标目录不一致")
	}
	return out, nil
}
func (s *Store) LibraryImportStatus(ctx context.Context, id string) (protocol.LibraryImportStatus, error) {
	key, err := importKey(id)
	if err != nil {
		return protocol.LibraryImportStatus{}, err
	}
	cfg, err := s.Config(ctx, key, json.RawMessage(`null`))
	if err != nil {
		return protocol.LibraryImportStatus{}, err
	}
	if cfg.Revision == 0 {
		return protocol.LibraryImportStatus{}, fault.New(404, "not_found", "导入回执不存在")
	}
	r, err := readImportReceipt(cfg)
	return protocol.LibraryImportStatus{Status: r.Status, Result: r.Result}, err
}
func (s *Store) BeginLibraryImport(ctx context.Context, b filebrowser.ImportBatch) (protocol.LibraryImportStatus, error) {
	key, err := importKey(b.RequestID)
	if err != nil {
		return protocol.LibraryImportStatus{}, err
	}
	var result protocol.LibraryImportStatus
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		cfg, err := readConfig(ctx, tx, key, json.RawMessage(`null`))
		if err != nil {
			return err
		}
		if cfg.Revision > 0 {
			r, err := checkImportReceipt(cfg, b)
			result = protocol.LibraryImportStatus{Status: r.Status, Result: r.Result}
			return err
		}
		// Check the real selected hierarchy before retaining a new running request.
		return s.withImportHierarchy(ctx, tx, func(state *libraryState, save func() error) error {
			if b.ParentID != nil {
				found := false
				for _, f := range state.Folders {
					if f.ID == *b.ParentID {
						found = true
					}
				}
				if !found {
					return fault.New(404, "not_found", "目标文件夹不存在")
				}
			}
			raw, err := json.Marshal(importReceipt{Fingerprint: b.Fingerprint, ParentID: b.ParentID, Status: "running"})
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO configs VALUES(?,?,?)", key, 1, string(raw))
			result.Status = "running"
			return err
		})
	})
	return result, err
}
func (s *Store) CompleteLibraryImport(ctx context.Context, commit filebrowser.ImportCommit) (protocol.LibraryImportResult, error) {
	var result protocol.LibraryImportResult
	b := commit.Batch
	if err := filebrowser.ValidateImport(b); err != nil {
		return result, err
	}
	key, err := importKey(b.RequestID)
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		cfg, err := readConfig(ctx, tx, key, json.RawMessage(`null`))
		if err != nil {
			return err
		}
		receipt, err := checkImportReceipt(cfg, b)
		if err != nil {
			return err
		}
		if receipt.Result != nil {
			result = *receipt.Result
			return nil
		}
		for _, entry := range commit.Entries {
			var raw string
			if err := tx.QueryRowContext(ctx, "SELECT value FROM resources WHERE id=?", entry.Original.ID).Scan(&raw); err != nil {
				return err
			}
			var r protocol.Resource
			if err := json.Unmarshal([]byte(raw), &r); err != nil {
				return err
			}
			if r != entry.Original {
				return fault.New(409, "import_content_changed", "导入原件回执发生改变")
			}
		}
		return s.withImportHierarchy(ctx, tx, func(state *libraryState, save func() error) error {
			result, err = filebrowser.ApplyImport(state, commit, s.now().UTC().Format(time.RFC3339Nano))
			if err != nil {
				return err
			}
			if err = save(); err != nil {
				return err
			}
			receipt.Status = "completed"
			receipt.Result = &result
			raw, err := json.Marshal(receipt)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE configs SET revision=?,value=? WHERE id=?", cfg.Revision+1, string(raw), key)
			return err
		})
	})
	return result, err
}

// Source selection is serialized in the owner DB. A retained legacy hierarchy
// keeps its checked original schema and metadata; no competing overlay is made.
func (s *Store) withImportHierarchy(ctx context.Context, tx *sql.Tx, apply func(*libraryState, func() error) error) error {
	cfg, err := readConfig(ctx, tx, "file_browser_metadata_v1", json.RawMessage(`null`))
	if err != nil {
		return err
	}
	p := filepath.Join(s.root, "file-library.sqlite3")
	_, legacyErr := os.Lstat(p)
	if legacyErr != nil && !os.IsNotExist(legacyErr) {
		return legacyErr
	}
	if cfg.Revision > 0 && legacyErr == nil {
		return fault.New(503, "library_corrupt", "文件层次存在两个持久来源，必须先显式迁入")
	}
	if legacyErr == nil {
		db, err := sqlite.Open(ctx, p, false)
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
			return apply(&state, func() error { return saveImportLegacy(ctx, legacy, state) })
		})
	}
	state := libraryState{Folders: []protocol.LibraryFolder{}, Entries: map[string]libraryMetadata{}}
	if cfg.Revision > 0 {
		if err := decodeLibraryJSON(string(cfg.Value), &state); err != nil {
			return err
		}
	}
	if state.Folders == nil || state.Entries == nil {
		return fault.New(503, "library_corrupt", "文件层次元数据不完整")
	}
	return apply(&state, func() error {
		raw, err := json.Marshal(state)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO configs VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,value=excluded.value", "file_browser_metadata_v1", cfg.Revision+1, string(raw))
		return err
	})
}
