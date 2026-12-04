package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
)

func saveLegacyLibraryChange(ctx context.Context, tx *sql.Tx, state libraryState, change filebrowser.Change) error {
	if change.Entity == "entries" {
		entry := state.Entries[change.ID]
		raw, err := json.Marshal(entry.Metadata)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO library_entries VALUES(?,?,?,?) ON CONFLICT(resource_id) DO UPDATE SET folder_id=excluded.folder_id,metadata=excluded.metadata`, change.ID, entry.FolderID, entry.Source, string(raw))
		return err
	}
	if change.Action == "remove" {
		_, err := tx.ExecContext(ctx, "DELETE FROM library_folders WHERE id=?", change.ID)
		return err
	}
	for _, folder := range state.Folders {
		if folder.ID == change.ID {
			metadata := map[string]any{}
			if change.Action != "create" {
				var raw string
				if err := tx.QueryRowContext(ctx, "SELECT metadata FROM library_folders WHERE id=?", change.ID).Scan(&raw); err != nil {
					return err
				}
				if err := decodeLibraryJSON(raw, &metadata); err != nil {
					return err
				}
			}
			metadata["core_library_revision"] = folder.Revision
			metadata["core_library_updated_at"] = folder.UpdatedAt
			raw, err := json.Marshal(metadata)
			if err != nil {
				return err
			}
			if change.Action == "create" {
				_, err = tx.ExecContext(ctx, "INSERT INTO library_folders VALUES(?,?,?,?,?)", folder.ID, folder.ParentID, folder.Name, "core", string(raw))
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE library_folders SET parent_id=?,name=?,metadata=? WHERE id=?", folder.ParentID, folder.Name, string(raw), folder.ID)
			}
			return err
		}
	}
	return sql.ErrNoRows
}
