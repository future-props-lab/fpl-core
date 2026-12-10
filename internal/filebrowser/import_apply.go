package filebrowser

import (
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"path"
)

// ApplyImport adds only absent presentation links. Retrying a partial original
// import never resets an entry that the user has since renamed, moved or hidden.
func ApplyImport(state *State, commit ImportCommit, stamp string) (protocol.LibraryImportResult, error) {
	b := commit.Batch
	result := protocol.LibraryImportResult{RequestID: b.RequestID}
	if state == nil || state.Entries == nil || state.Folders == nil {
		return result, importInvalid()
	}
	if err := checkParent(state, "", b.ParentID); err != nil {
		return result, err
	}
	paths := map[string]*string{"": b.ParentID}
	var folder func(string) (*string, error)
	folder = func(p string) (*string, error) {
		if id, ok := paths[p]; ok {
			return id, nil
		}
		parentPath := path.Dir(p)
		if parentPath == "." {
			parentPath = ""
		}
		parentID, err := folder(parentPath)
		if err != nil {
			return nil, err
		}
		name := path.Base(p)
		id := ""
		for _, f := range state.Folders {
			if parent(f.ParentID) == parent(parentID) && foldImport(f.Name) == foldImport(name) {
				id = f.ID
				break
			}
		}
		if id == "" {
			id = ImportID(b.RequestID, "folder", p)
			if folderIndex(state, id) >= 0 {
				return nil, conflict()
			}
			state.Folders = append(state.Folders, protocol.LibraryFolder{ID: id, ParentID: parentID, Name: name, Revision: 1, UpdatedAt: &stamp})
		}
		paths[p] = &id
		result.Folders++
		return &id, nil
	}
	entries := map[string]protocol.Resource{}
	for _, e := range commit.Entries {
		if _, exists := entries[e.Path]; exists {
			return result, importInvalid()
		}
		entries[e.Path] = e.Original
	}
	for _, m := range b.Members {
		if m.Directory {
			if _, err := folder(m.Path); err != nil {
				return result, err
			}
			continue
		}
		original, ok := entries[m.Path]
		if !ok || original.ID != ImportID(b.RequestID, "file", m.Path) || original.ByteSize != m.Size || original.SHA256 != m.SHA256 {
			return result, importInvalid()
		}
		p := path.Dir(m.Path)
		if p == "." {
			p = ""
		}
		parentID, err := folder(p)
		if err != nil {
			return result, err
		}
		if _, exists := state.Entries[original.ID]; !exists {
			source := "import:" + b.RequestID
			state.Entries[original.ID] = Metadata{FolderID: parentID, Source: &source, Metadata: map[string]any{"core_library_revision": int64(1), "core_library_updated_at": stamp}}
		}
		result.Files++
	}
	if result.Files != len(commit.Entries) {
		return result, importInvalid()
	}
	return result, nil
}
