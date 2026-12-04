package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
)

// INSERT-only preserves opaque source metadata and any user edits retained by a
// partially completed legacy request. A retry reconciles deterministic IDs.
func saveImportLegacy(ctx context.Context, tx *sql.Tx, state libraryState) error {
	for _, f := range state.Folders {
		raw, err := json.Marshal(map[string]any{"core_library_revision": f.Revision, "core_library_updated_at": f.UpdatedAt})
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO library_folders VALUES(?,?,?,?,?) ON CONFLICT(id) DO NOTHING", f.ID, f.ParentID, f.Name, "core", string(raw)); err != nil {
			return err
		}
	}
	for id, e := range state.Entries {
		raw, err := json.Marshal(e.Metadata)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO library_entries VALUES(?,?,?,?) ON CONFLICT(resource_id) DO NOTHING", id, e.FolderID, e.Source, string(raw)); err != nil {
			return err
		}
	}
	return nil
}
