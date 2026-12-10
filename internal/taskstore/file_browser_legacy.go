package taskstore

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type libraryReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readLegacyLibrary(ctx context.Context, db libraryReader) (libraryState, error) {
	empty := libraryState{Folders: []protocol.LibraryFolder{}, Entries: map[string]libraryMetadata{}}
	rows, err := db.QueryContext(ctx, "SELECT id,parent_id,name,metadata FROM library_folders ORDER BY rowid")
	if err != nil {
		return empty, err
	}
	for rows.Next() {
		var f protocol.LibraryFolder
		var raw string
		if err := rows.Scan(&f.ID, &f.ParentID, &f.Name, &raw); err != nil {
			rows.Close()
			return empty, err
		}
		metadata := map[string]any{}
		if err := decodeLibraryJSON(raw, &metadata); err != nil {
			rows.Close()
			return empty, err
		}
		f.Revision, f.UpdatedAt, err = libraryPresentation(metadata)
		if err != nil {
			rows.Close()
			return empty, err
		}
		empty.Folders = append(empty.Folders, f)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return empty, err
	}
	rows, err = db.QueryContext(ctx, "SELECT resource_id,folder_id,source,metadata FROM library_entries")
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		var entry libraryMetadata
		if err := rows.Scan(&id, &entry.FolderID, &entry.Source, &raw); err != nil {
			return empty, err
		}
		if err := decodeLibraryJSON(raw, &entry.Metadata); err != nil {
			return empty, err
		}
		empty.Entries[id] = entry
	}
	return empty, rows.Err()
}
