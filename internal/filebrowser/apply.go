package filebrowser

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"math"
	"slices"
)

func missing() error { return fault.New(404, "not_found", "文件或文件夹不存在") }
func conflict() error {
	return fault.New(409, "revision_conflict", "文件已被修改，请刷新后重试")
}
func folderIndex(state *State, id string) int {
	return slices.IndexFunc(state.Folders, func(f protocol.LibraryFolder) bool { return f.ID == id })
}
func checkParent(state *State, id string, parentID *string) error {
	seen := map[string]bool{id: true}
	for current := parent(parentID); current != ""; {
		if seen[current] {
			return fault.New(422, "validation", "不能将文件夹移入自身或子文件夹")
		}
		seen[current] = true
		index := folderIndex(state, current)
		if index < 0 {
			return missing()
		}
		current = parent(state.Folders[index].ParentID)
	}
	return nil
}
func checkDuplicate(state *State, id, name string, parentID *string) error {
	for _, f := range state.Folders {
		if f.ID != id && parent(f.ParentID) == parent(parentID) && textutil.Fold(f.Name) == textutil.Fold(name) {
			return fault.New(409, "revision_conflict", "目标位置已有同名文件夹")
		}
	}
	return nil
}
func metadataRevision(metadata map[string]any) (int64, error) {
	value, ok := metadata["core_library_revision"]
	if !ok {
		return 1, nil
	}
	var result int64
	switch n := value.(type) {
	case json.Number:
		var err error
		result, err = n.Int64()
		if err != nil {
			return 0, err
		}
	case int64:
		result = n
	default:
		return 0, invalidChange()
	}
	if result < 1 {
		return 0, invalidChange()
	}
	return result, nil
}

// Apply changes only hierarchy presentation. Removing an entry never deletes
// immutable original bytes or a resource used by an existing project/task.
func Apply(state *State, change Change, original *protocol.Resource, stamp string) (any, error) {
	if state == nil || state.Folders == nil || state.Entries == nil {
		return nil, fault.New(503, "library_corrupt", "文件层级元数据不完整")
	}

	if change.Action == "create" && change.Name == nil {
		return nil, invalidChange()
	}
	if change.Entity == "folders" {
		index := folderIndex(state, change.ID)
		if change.Action == "create" {
			if index >= 0 {
				return nil, conflict()
			}
			if err := checkParent(state, change.ID, change.ParentID); err != nil {
				return nil, err
			}
			if err := checkDuplicate(state, change.ID, *change.Name, change.ParentID); err != nil {
				return nil, err
			}
			out := protocol.LibraryFolder{ID: change.ID, Name: *change.Name, ParentID: change.ParentID, Revision: 1, UpdatedAt: &stamp}
			state.Folders = append(state.Folders, out)
			return out, nil
		}
		if index < 0 {
			return nil, missing()
		}
		out := state.Folders[index]
		if out.Revision != change.Expected || out.Revision == math.MaxInt64 {
			return nil, conflict()
		}
		if change.Action == "remove" {
			for _, f := range state.Folders {
				if parent(f.ParentID) == out.ID {
					return nil, fault.New(422, "validation", "请先移走或移除文件夹内的内容，再删除空文件夹")
				}
			}
			for _, entry := range state.Entries {
				if parent(entry.FolderID) == out.ID && entry.Metadata["core_library_hidden"] != true {
					return nil, fault.New(422, "validation", "请先移走或移除文件夹内的内容，再删除空文件夹")
				}
			}
			state.Folders = append(state.Folders[:index], state.Folders[index+1:]...)
			return map[string]bool{"deleted": true}, nil
		}
		if change.Name != nil {
			out.Name = *change.Name
		}
		if change.ParentSet {
			out.ParentID = change.ParentID
		}
		if err := checkParent(state, out.ID, out.ParentID); err != nil {
			return nil, err
		}
		if err := checkDuplicate(state, out.ID, out.Name, out.ParentID); err != nil {
			return nil, err
		}
		out.Revision++
		out.UpdatedAt = &stamp
		state.Folders[index] = out
		return out, nil
	}
	if original == nil || original.ID != change.ID {
		return nil, missing()
	}
	entry := state.Entries[change.ID]
	if entry.Metadata == nil {
		entry.Metadata = map[string]any{}
	}
	if flag := entry.Metadata["core_library_hidden"]; flag != nil {
		hidden, ok := flag.(bool)
		if !ok {
			return nil, invalidChange()
		}
		if hidden {
			return nil, missing()
		}
	}
	revision, err := metadataRevision(entry.Metadata)
	if err != nil {
		return nil, err
	}
	if revision != change.Expected || revision == math.MaxInt64 {
		return nil, conflict()
	}
	if change.ParentSet {
		entry.FolderID = change.ParentID
	}
	if err := checkParent(state, "", entry.FolderID); err != nil {
		return nil, err
	}
	if change.Name != nil {
		entry.Metadata["core_library_name"] = *change.Name
	}
	if change.Action == "remove" {
		entry.Metadata["core_library_hidden"] = true
	}
	entry.Metadata["core_library_revision"] = revision + 1
	entry.Metadata["core_library_updated_at"] = stamp
	if entry.Source == nil {
		source := "core"
		entry.Source = &source
	}
	state.Entries[change.ID] = entry
	out := protocol.LibraryEntry{Resource: *original, FolderID: entry.FolderID, Source: entry.Source, Metadata: entry.Metadata, Revision: revision + 1, UpdatedAt: &stamp, MediaKind: kind(original.MIMEType)}
	if name, ok := entry.Metadata["core_library_name"].(string); ok && name != "" {
		out.Name = name
	}
	return out, nil
}
