package filebrowser

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

type alternateRepository struct {
	folders []protocol.LibraryFolder
	entries []protocol.LibraryEntry
}

func (r alternateRepository) FileBrowserFolders(context.Context) ([]protocol.LibraryFolder, error) {
	return r.folders, nil
}
func (r alternateRepository) FileBrowserEntries(context.Context) ([]protocol.LibraryEntry, error) {
	return r.entries, nil
}
func TestFolderCursorAndUnicodeSearchUseReplaceableFacts(t *testing.T) {
	folder := "child"
	parent := "parent"
	repo := alternateRepository{folders: []protocol.LibraryFolder{{ID: parent, Name: "Root"}, {ID: folder, ParentID: &parent, Name: "Child"}}, entries: []protocol.LibraryEntry{{Resource: protocol.Resource{ID: "a", Name: "Straße.txt", MIMEType: "text/plain", ByteSize: 1}, FolderID: &folder}, {Resource: protocol.Resource{ID: "b", Name: "z.png", MIMEType: "image/png", ByteSize: 2}, FolderID: &folder}}}
	s := Service{Repository: repo}
	q := protocol.LibraryQuery{FolderID: folder, Limit: 1, Kind: "all", Sort: "name"}
	out, err := s.Page(context.Background(), q)
	if err != nil || len(out.Breadcrumbs) != 2 || out.FileCount != 2 || out.NextCursor == nil || out.Items[0].ID != "a" {
		t.Fatalf("page: %+v %v", out, err)
	}
	q.After = *out.NextCursor
	out, err = s.Page(context.Background(), q)
	if err != nil || len(out.Items) != 1 || out.Items[0].MediaKind != "image" || out.NextCursor != nil {
		t.Fatalf("cursor: %+v %v", out, err)
	}
	q.After = ""
	q.FolderID = ""
	q.Search = "STRASSE"
	out, err = s.Page(context.Background(), q)
	if err != nil || len(out.Items) != 1 || out.Items[0].ID != "a" {
		t.Fatalf("Unicode search: %+v %v", out, err)
	}
	q.After = "missing"
	if _, err := s.Page(context.Background(), q); err == nil {
		t.Fatal("unknown cursor accepted")
	}
}
func TestBrokenFolderRelationshipsFailInsteadOfReturningEmptyState(t *testing.T) {
	self := "cycle"
	s := Service{Repository: alternateRepository{folders: []protocol.LibraryFolder{{ID: self, ParentID: &self}}}}
	q := protocol.LibraryQuery{FolderID: self, Limit: 100, Kind: "all", Sort: "updated"}
	if _, err := s.Page(context.Background(), q); err == nil {
		t.Fatal("cycle hidden")
	}
	q.FolderID = "missing"
	if _, err := s.Page(context.Background(), q); err == nil {
		t.Fatal("missing folder hidden")
	}
}
