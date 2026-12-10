package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func importBatch(t *testing.T) filebrowser.ImportBatch {
	t.Helper()
	members := []filebrowser.ImportMember{}
	for _, name := range []string{"目录/一.txt", "目录/子/二.txt"} {
		data := []byte(name)
		members = append(members, filebrowser.ImportMember{Path: name, Size: int64(len(data)), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }})
	}
	b, err := filebrowser.DirectoryImport(context.Background(), "00112233-4455-4677-8899-aabbccddeeff", nil, members)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func retainImportOriginals(t *testing.T, s *Store, b filebrowser.ImportBatch) filebrowser.ImportCommit {
	t.Helper()
	c := filebrowser.ImportCommit{Batch: b}
	for _, m := range b.Members {
		r := protocol.Resource{ID: filebrowser.ImportID(b.RequestID, "file", m.Path), Name: filepath.Base(m.Path), MIMEType: "text/plain", ApplicationID: "core", SHA256: m.SHA256, ByteSize: m.Size}
		if _, err := s.RecordResource(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		c.Entries = append(c.Entries, filebrowser.ImportEntry{Path: m.Path, Original: r})
	}
	return c
}
func TestLibraryImportRecoversRetainedOriginalsAndPreservesCompletedUserEdits(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint("legacy-", legacy), func(t *testing.T) {
			s, root := testStore(t)
			ctx := context.Background()
			if legacy {
				db, err := sqlite.Create(ctx, filepath.Join(root, "file-library.sqlite3"))
				if err != nil {
					t.Fatal(err)
				}
				schema, _ := os.ReadFile("testdata/file-library-schema.sql")
				_, err = db.Exec(string(schema))
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			b := importBatch(t)
			status, err := s.BeginLibraryImport(ctx, b)
			if err != nil || status.Status != "running" {
				t.Fatal(status, err)
			}
			commit := retainImportOriginals(t, s, b)
			// Simulate interruption after original receipts and before hierarchy/finish.
			s.Close()
			s, err = Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			status, err = s.LibraryImportStatus(ctx, b.RequestID)
			if err != nil || status.Result != nil || status.Status != "running" {
				t.Fatal(status, err)
			}
			var wg sync.WaitGroup
			errs := make(chan error, 8)
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r, err := s.CompleteLibraryImport(ctx, commit)
					if err == nil && (r.Files != 2 || r.Folders != 2) {
						err = fmt.Errorf("bad count: %+v", r)
					}
					errs <- err
				}()
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatal(err)
				}
			}
			folders, err := s.FileBrowserFolders(ctx)
			if err != nil || len(folders) != 2 {
				t.Fatal(folders, err)
			}
			entries, err := s.FileBrowserEntries(ctx)
			if err != nil || len(entries) != 2 {
				t.Fatal(entries, err)
			}
			id := commit.Entries[0].Original.ID
			_, err = s.ApplyFileLibrary(ctx, filebrowser.Change{Entity: "entries", Action: "remove", ID: id, Expected: 1})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.CompleteLibraryImport(ctx, commit); err != nil {
				t.Fatal(err)
			}
			entries, err = s.FileBrowserEntries(ctx)
			if err != nil || len(entries) != 1 {
				t.Fatal("retry revived hidden file", entries, err)
			}
			changed := b
			changed.Fingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			if _, err = s.BeginLibraryImport(ctx, changed); err == nil {
				t.Fatal("same request accepted different content")
			}
			if legacy {
				cfg, err := s.Config(ctx, "file_browser_metadata_v1", json.RawMessage(`null`))
				if err != nil || cfg.Revision != 0 {
					t.Fatal("created competing hierarchy", cfg, err)
				}
			}
		})
	}
}
func TestLibraryImportFinishRollsBackHierarchyOnReceiptFailure(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	b := importBatch(t)
	if _, err := s.BeginLibraryImport(ctx, b); err != nil {
		t.Fatal(err)
	}
	commit := retainImportOriginals(t, s, b)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_import_finish BEFORE UPDATE ON configs WHEN NEW.id LIKE 'library-import:%' BEGIN SELECT RAISE(ABORT,'synthetic receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteLibraryImport(ctx, commit); err == nil {
		t.Fatal("finish should fail")
	}
	folders, err := s.FileBrowserFolders(ctx)
	if err != nil || len(folders) != 0 {
		t.Fatal("hierarchy escaped receipt transaction", folders, err)
	}
	status, err := s.LibraryImportStatus(ctx, b.RequestID)
	if err != nil || status.Status != "running" {
		t.Fatal(status, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_import_finish"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteLibraryImport(ctx, commit); err != nil {
		t.Fatal(err)
	}
}
func TestLibraryImportPreservesOriginalRunningReceiptAndOpaqueMovedEntry(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	b := importBatch(t)
	commit := retainImportOriginals(t, s, b)
	raw, _ := json.Marshal(map[string]any{"fingerprint": b.Fingerprint, "parent_id": nil, "status": "running"})
	if _, err := s.SaveConfig(ctx, "library-import:"+b.RequestID, raw, 0); err != nil {
		t.Fatal(err)
	}
	source := "original-import"
	state := libraryState{Folders: []protocol.LibraryFolder{}, Entries: map[string]libraryMetadata{commit.Entries[0].Original.ID: {Source: &source, Metadata: map[string]any{"core_library_revision": 7, "core_library_name": "User renamed", "opaque": "retained"}}}}
	raw, _ = json.Marshal(state)
	if _, err := s.SaveConfig(ctx, "file_browser_metadata_v1", raw, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteLibraryImport(ctx, commit); err != nil {
		t.Fatal(err)
	}
	entries, err := s.FileBrowserEntries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.ID == commit.Entries[0].Original.ID && (entry.Name != "User renamed" || entry.Revision != 7 || entry.FolderID != nil || entry.Metadata["opaque"] != "retained") {
			t.Fatal(entry)
		}
	}
}
