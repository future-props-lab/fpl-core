package taskstore

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"path/filepath"
	"testing"
)

func TestFileBrowserReadsBeyondLegacyCapAndRespectsHiddenResources(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	for i := 0; i < 501; i++ {
		_, err := s.RecordResource(ctx, protocol.Resource{ID: fmt.Sprintf("r%d", i), Name: "fact", MIMEType: "text/plain"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveConfig(ctx, "hidden_resources", json.RawMessage(`["r0"]`), 0); err != nil {
		t.Fatal(err)
	}
	rows, err := s.FileBrowserEntries(ctx)
	if err != nil || len(rows) != 500 {
		t.Fatalf("all resource facts: %d %v", len(rows), err)
	}
	for _, row := range rows {
		if row.ID == "r0" {
			t.Fatal("hidden resource listed")
		}
	}
}
func TestFileBrowserReadsCheckedLegacyHierarchyAndRejectsDrift(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	_, err := s.RecordResource(ctx, protocol.Resource{ID: "r", Name: "original.png", MIMEType: "image/png"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "file-library.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE _fpl_service_schema(position INTEGER,service TEXT,version TEXT,checksum TEXT);CREATE TABLE library_folders(id TEXT,parent_id TEXT,name TEXT,metadata TEXT);CREATE TABLE library_entries(resource_id TEXT,folder_id TEXT,source TEXT,metadata TEXT);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO _fpl_service_schema VALUES(0,'core-file-library','file-library-v1',?)`, legacyFileLibraryChecksum); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO library_folders VALUES('folder',NULL,'Preserved','{"core_library_revision":3}'); INSERT INTO library_entries VALUES('r','folder','legacy','{"core_library_name":"renamed.png","core_library_revision":4}');`); err != nil {
		t.Fatal(err)
	}
	folders, err := s.FileBrowserFolders(ctx)
	if err != nil || len(folders) != 1 || folders[0].Revision != 3 {
		t.Fatalf("folder facts %+v %v", folders, err)
	}
	entries, err := s.FileBrowserEntries(ctx)
	if err != nil || len(entries) != 1 || entries[0].Name != "renamed.png" || entries[0].Revision != 4 || entries[0].FolderID == nil {
		t.Fatalf("entry facts %+v %v", entries, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE library_entries SET metadata='{"core_library_revision":5,"core_library_hidden":true}' WHERE resource_id='r'`); err != nil {
		t.Fatal(err)
	}
	entries, err = s.FileBrowserEntries(ctx)
	if err != nil || len(entries) != 0 {
		t.Fatalf("legacy removed file resurfaced: %+v %v", entries, err)
	}
	if _, err := s.Resource(ctx, "r"); err != nil {
		t.Fatal("original resource was removed", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE _fpl_service_schema SET checksum='drift'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileBrowserFolders(ctx); err == nil {
		t.Fatal("drift turned into empty hierarchy")
	}
}
