package filebrowser

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

type exportFacts struct {
	folders   []protocol.LibraryFolder
	entries   []protocol.LibraryEntry
	originals map[string]protocol.Resource
}

func (r exportFacts) FileBrowserFolders(context.Context) ([]protocol.LibraryFolder, error) {
	return r.folders, nil
}
func (r exportFacts) FileBrowserExportEntries(context.Context) ([]protocol.LibraryEntry, error) {
	return r.entries, nil
}
func (r exportFacts) Resource(_ context.Context, id string) (protocol.Resource, error) {
	value, ok := r.originals[id]
	if !ok {
		return value, missing()
	}
	return value, nil
}
func TestExportPlanUsesVisibleNamesAndImmutableReceiptsWithOriginalOrdering(t *testing.T) {
	folder := "folder"
	originals := map[string]protocol.Resource{"a": {ID: "a", Name: "original-a.txt", MIMEType: "text/plain", ByteSize: 1, SHA256: "a"}, "b": {ID: "b", Name: "original-b.txt", MIMEType: "text/plain", ByteSize: 1, SHA256: "b"}}
	entries := []protocol.LibraryEntry{}
	for _, id := range []string{"a", "b"} {
		entry := protocol.LibraryEntry{Resource: originals[id], FolderID: &folder, Revision: 2}
		entry.Name = "Same.txt"
		entries = append(entries, entry)
	}
	facts := exportFacts{folders: []protocol.LibraryFolder{{ID: folder, Name: "Folder", Revision: 1}}, entries: entries, originals: originals}
	plan, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Members) != 3 || plan.Members[0].Path != "Folder/" || plan.Members[1].Path != "Folder/Same.txt" || plan.Members[2].Path != "Folder/Same (2).txt" || plan.Members[1].Original.Name != "original-a.txt" || plan.Fingerprint == "" {
		t.Fatal(plan)
	}
	subtree, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{FolderID: folder})
	if err != nil || len(subtree.Members) != 2 || subtree.Members[0].Path != "Same.txt" {
		t.Fatal(subtree, err)
	}
	facts.entries[0].Revision++
	changed, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{})
	if err != nil || changed.Fingerprint == plan.Fingerprint {
		t.Fatal("revision omitted from snapshot", err)
	}
	facts.originals["a"] = protocol.Resource{ID: "foreign", Name: "wrong", ByteSize: 1}
	if _, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{}); err == nil {
		t.Fatal("mismatched original accepted")
	}
}
func TestExportPlanRejectsUnknownRootsCyclesAndCapacityOverflow(t *testing.T) {
	root := "root"
	facts := exportFacts{folders: []protocol.LibraryFolder{{ID: root, Name: "Root", ParentID: &root}}, originals: map[string]protocol.Resource{}}
	if _, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{}); err == nil {
		t.Fatal("cycle accepted")
	}
	facts.folders = nil
	if _, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{FolderID: "missing"}); err == nil {
		t.Fatal("missing folder became empty")
	}
	original := protocol.Resource{ID: "large", Name: "large.bin", ByteSize: (256 << 20) + 1}
	facts.originals["large"] = original
	facts.entries = []protocol.LibraryEntry{{Resource: original}}
	if _, err := (ExportService{Repository: facts}).Plan(context.Background(), protocol.LibraryExportQuery{}); err == nil {
		t.Fatal("oversized export accepted")
	}
}
