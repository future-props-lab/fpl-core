package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func libraryMutation(entity, action, id, raw string) protocol.LibraryMutation {
	return protocol.LibraryMutation{Entity: entity, Action: action, ID: id, Input: json.RawMessage(raw)}
}
func TestFileLibraryWritesPreserveNativeAndOriginalHierarchyRules(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint("legacy-", legacy), func(t *testing.T) {
			s, root := testStore(t)
			ctx := context.Background()
			var db *sql.DB
			if legacy {
				var err error
				db, err = sqlite.Create(ctx, filepath.Join(root, "file-library.sqlite3"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				schema, err := os.ReadFile("testdata/file-library-schema.sql")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(ctx, string(schema)); err != nil {
					t.Fatal(err)
				}
			}
			original := protocol.Resource{ID: "original", Name: "original.txt", MIMEType: "text/plain", ByteSize: 1}
			if _, err := s.RecordResource(ctx, original); err != nil {
				t.Fatal(err)
			}
			create := func(name string, parent *string) protocol.LibraryFolder {
				raw, _ := json.Marshal(map[string]any{"name": name, "parent_id": parent})
				out, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "create", "", string(raw)))
				if err != nil {
					t.Fatal(err)
				}
				return out.(protocol.LibraryFolder)
			}
			folder := create("Straße", nil)
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "create", "", `{"name":"STRASSE"}`)); err == nil {
				t.Fatal("casefold duplicate accepted")
			}
			child := create("Child", &folder.ID)
			if legacy {
				if _, err := db.ExecContext(ctx, `UPDATE library_folders SET source='preserved',metadata='{"core_library_revision":1,"opaque":{"v":17}}' WHERE id=?`, folder.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "patch", folder.ID, fmt.Sprintf(`{"expected_revision":1,"parent_id":%q}`, child.ID))); err == nil {
				t.Fatal("cycle accepted")
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "patch", folder.ID, `{"expected_revision":1,"name":"Renamed folder"}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "patch", folder.ID, `{"expected_revision":1,"name":"Stale"}`)); err == nil {
				t.Fatal("stale revision accepted")
			}
			if legacy {
				var source, metadata string
				if err := db.QueryRowContext(ctx, `SELECT source,metadata FROM library_folders WHERE id=?`, folder.ID).Scan(&source, &metadata); err != nil {
					t.Fatal(err)
				}
				if source != "preserved" || !strings.Contains(metadata, `"opaque":{"v":17}`) {
					t.Fatal(source, metadata)
				}
				cfg, err := s.Config(ctx, "file_browser_metadata_v1", json.RawMessage(`null`))
				if err != nil || cfg.Revision != 0 {
					t.Fatal("legacy silently copied", cfg, err)
				}
			}
			out, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("entries", "patch", original.ID, fmt.Sprintf(`{"expected_revision":1,"name":"Renamed.txt","folder_id":%q}`, folder.ID)))
			if err != nil {
				t.Fatal(err)
			}
			entry := out.(protocol.LibraryEntry)
			if entry.Name != "Renamed.txt" || entry.Revision != 2 || entry.FolderID == nil || *entry.FolderID != folder.ID {
				t.Fatal(entry)
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "remove", folder.ID, `{"expected_revision":2}`)); err == nil {
				t.Fatal("nonempty folder removed")
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("entries", "patch", original.ID, `{"expected_revision":2,"folder_id":null}`)); err != nil {
				t.Fatal(err)
			}
			entries, err := s.FileBrowserEntries(ctx)
			if err != nil || len(entries) != 1 || entries[0].FolderID != nil || entries[0].Name != "Renamed.txt" {
				t.Fatal(entries, err)
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("entries", "remove", original.ID, `{"expected_revision":3}`)); err != nil {
				t.Fatal(err)
			}
			entries, err = s.FileBrowserEntries(ctx)
			if err != nil || len(entries) != 0 {
				t.Fatal("removed entry visible", entries, err)
			}
			got, err := s.Resource(ctx, original.ID)
			if err != nil || got.Name != original.Name {
				t.Fatal("original changed", got, err)
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "remove", child.ID, `{"expected_revision":1}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "remove", folder.ID, `{"expected_revision":2}`)); err != nil {
				t.Fatal(err)
			}
			folders, err := s.FileBrowserFolders(ctx)
			if err != nil || len(folders) != 0 {
				t.Fatal(folders, err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			entries, err = reopened.FileBrowserEntries(ctx)
			if err != nil || len(entries) != 0 {
				t.Fatal("removal lost on restart", entries, err)
			}
		})
	}
}
func TestFileLibraryCASAllowsOneConcurrentFolderChange(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	out, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "create", "", `{"name":"Root"}`))
	if err != nil {
		t.Fatal(err)
	}
	folder := out.(protocol.LibraryFolder)
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "patch", folder.ID, fmt.Sprintf(`{"expected_revision":1,"name":"Name %d"}`, i)))
			if err == nil {
				accepted.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal("CAS winners", accepted.Load())
	}
}

func TestLibraryWriteRejectsDamagedLegacyWithoutCreatingNativeHierarchy(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	db, err := sqlite.Create(ctx, filepath.Join(root, "file-library.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema, err := os.ReadFile("testdata/file-library-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE _fpl_service_schema SET checksum='drift'`); err != nil {
		t.Fatal(err)
	}
	if _, err := (filebrowser.WriteService{Repository: s}).Mutate(ctx, libraryMutation("folders", "create", "", `{"name":"Must not create"}`)); err == nil {
		t.Fatal("corrupt store accepted write")
	}
	cfg, err := s.Config(ctx, "file_browser_metadata_v1", json.RawMessage(`null`))
	if err != nil || cfg.Revision != 0 {
		t.Fatal("corrupt legacy replaced", cfg, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM library_folders").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
