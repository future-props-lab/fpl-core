package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
)

// Metadata is Core-owned. Applications receive only the normalized public DTO.
type libraryMetadata = filebrowser.Metadata
type libraryState = filebrowser.State

func decodeLibraryJSON(raw string, out any) error {
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.UseNumber()
	return d.Decode(out)
}
func libraryPresentation(metadata map[string]any) (int64, *string, error) {
	revision := int64(1)
	if value, ok := metadata["core_library_revision"]; ok {
		number, ok := value.(json.Number)
		if !ok {
			return 0, nil, fmt.Errorf("文件元数据修订类型无效")
		}
		var err error
		revision, err = number.Int64()
		if err != nil || revision < 1 {
			return 0, nil, fmt.Errorf("文件元数据修订无效")
		}
	}
	for _, key := range []string{"core_library_updated_at", "updated_at", "created_at"} {
		if value, ok := metadata[key].(string); ok && value != "" {
			return revision, &value, nil
		}
	}
	return revision, nil, nil
}
func (s *Store) fileBrowserMetadata(ctx context.Context) (libraryState, error) {
	empty := libraryState{Folders: []protocol.LibraryFolder{}, Entries: map[string]libraryMetadata{}}
	cfg, err := s.Config(ctx, "file_browser_metadata_v1", json.RawMessage(`null`))
	if err != nil {
		return empty, err
	}
	path := filepath.Join(s.root, "file-library.sqlite3")
	_, legacyErr := os.Lstat(path)
	if legacyErr != nil && !os.IsNotExist(legacyErr) {
		return empty, legacyErr
	}
	if cfg.Revision > 0 {
		if legacyErr == nil {
			return empty, fmt.Errorf("文件层次存在两个持久来源，必须先显式迁入")
		}
		if err := decodeLibraryJSON(string(cfg.Value), &empty); err != nil {
			return empty, err
		}
		if empty.Folders == nil || empty.Entries == nil {
			return empty, fmt.Errorf("文件层次元数据不完整")
		}
		return empty, nil
	}
	// Fresh native accounts have no hierarchy overlay. An existing legacy store
	// is read in place, checked and never replaced by an empty database.
	if os.IsNotExist(legacyErr) {
		return empty, nil
	}
	db, err := sqlite.Open(ctx, path, true)
	if err != nil {
		return empty, err
	}
	defer db.Close()
	if err := checkLegacyFileLibrary(ctx, db); err != nil {
		return empty, err
	}
	return readLegacyLibrary(ctx, db)
}

func (s *Store) FileBrowserFolders(ctx context.Context) ([]protocol.LibraryFolder, error) {
	state, err := s.fileBrowserMetadata(ctx)
	return state.Folders, err
}
func (s *Store) FileBrowserEntries(ctx context.Context) ([]protocol.LibraryEntry, error) {
	state, err := s.fileBrowserMetadata(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Config(ctx, "hidden_resources", json.RawMessage(`[]`))
	if err != nil {
		return nil, err
	}
	var hidden []string
	if err := json.Unmarshal(cfg.Value, &hidden); err != nil {
		return nil, err
	}
	excluded := map[string]bool{}
	for _, id := range hidden {
		excluded[id] = true
	}
	// No legacy 500-row cap: the domain service owns filtering and cursor paging.
	rows, err := s.db.QueryContext(ctx, "SELECT value FROM resources ORDER BY rowid DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.LibraryEntry{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var entry protocol.LibraryEntry
		if err := decodeLibraryJSON(raw, &entry); err != nil {
			return nil, err
		}
		if excluded[entry.ID] {
			continue
		}
		entry.Revision = 1
		entry.Metadata = map[string]any{}
		if overlay, ok := state.Entries[entry.ID]; ok {
			entry.FolderID = overlay.FolderID
			entry.Source = overlay.Source
			entry.Metadata = overlay.Metadata
			if entry.Metadata == nil {
				entry.Metadata = map[string]any{}
			}
			entry.Revision, entry.UpdatedAt, err = libraryPresentation(entry.Metadata)
			if err != nil {
				return nil, err
			}
			if name, ok := entry.Metadata["core_library_name"].(string); ok && name != "" {
				entry.Name = name
			}
		}
		if flag := entry.Metadata["core_library_hidden"]; flag != nil {
			hidden, ok := flag.(bool)
			if !ok {
				return nil, fmt.Errorf("文件隐藏标记无效")
			}
			if hidden {
				continue
			}
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}
func checkLegacyFileLibrary(ctx context.Context, db libraryReader) error {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM _fpl_service_schema").Scan(&count); err != nil {
		return err
	}
	var service, version, checksum string
	var position int
	if err := db.QueryRowContext(ctx, "SELECT position,service,version,checksum FROM _fpl_service_schema").Scan(&position, &service, &version, &checksum); err != nil {
		return err
	}
	if count != 1 || position != 0 || service != "core-file-library" || version != "file-library-v1" || checksum != legacyFileLibraryChecksum {
		return fmt.Errorf("文件库迁移历史或归属不匹配")
	}
	return nil
}
