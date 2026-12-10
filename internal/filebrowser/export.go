package filebrowser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"path"
	"strings"
)

type ExportRepository interface {
	FileBrowserFolders(context.Context) ([]protocol.LibraryFolder, error)
	// Oldest first preserves the original export's duplicate-name allocation.
	FileBrowserExportEntries(context.Context) ([]protocol.LibraryEntry, error)
	Resource(context.Context, string) (protocol.Resource, error)
}
type ExportService struct{ Repository ExportRepository }

func (s ExportService) Plan(ctx context.Context, q protocol.LibraryExportQuery) (protocol.LibraryExportPlan, error) {
	out := protocol.LibraryExportPlan{FolderID: q.FolderID, Members: []protocol.LibraryExportMember{}}
	folders, err := s.Repository.FileBrowserFolders(ctx)
	if err != nil {
		return out, err
	}
	byID := map[string]protocol.LibraryFolder{}
	for _, f := range folders {
		if f.ID == "" {
			return out, invalidChange()
		}
		if _, ok := byID[f.ID]; ok {
			return out, invalidChange()
		}
		byID[f.ID] = f
	}
	if q.FolderID != "" {
		if _, ok := byID[q.FolderID]; !ok {
			return out, missing()
		}
	}
	used := map[string]bool{}
	unique := func(value string) string {
		directory, name := path.Split(value)
		extension := ""
		if index := strings.LastIndex(name, "."); index > 0 && index < len(name)-1 {
			extension = name[index:]
			name = name[:index]
		}
		candidate := value
		for number := 2; used[textutil.Fold(candidate)]; number++ {
			candidate = fmt.Sprintf("%s%s (%d)%s", directory, name, number, extension)
		}
		used[textutil.Fold(candidate)] = true
		return candidate
	}
	paths := map[string]*string{q.FolderID: new(string)}
	var resolve func(string, map[string]bool) (*string, error)
	resolve = func(id string, seen map[string]bool) (*string, error) {
		if value, ok := paths[id]; ok {
			return value, nil
		}
		folder, ok := byID[id]
		if !ok {
			return nil, nil
		}
		if seen[id] {
			return nil, fault.New(503, "library_corrupt", "文件夹关系存在循环")
		}
		seen[id] = true
		defer delete(seen, id)
		prefix, err := resolve(parent(folder.ParentID), seen)
		if err != nil || prefix == nil {
			return nil, err
		}
		name, err := validName(folder.Name)
		if err != nil {
			return nil, err
		}
		value := unique(path.Join(*prefix, name))
		paths[id] = &value
		return &value, nil
	}
	for _, folder := range folders {
		value, err := resolve(folder.ID, map[string]bool{})
		if err != nil {
			return out, err
		}
		if value != nil && *value != "" {
			out.Members = append(out.Members, protocol.LibraryExportMember{Path: *value + "/", ID: folder.ID, Revision: folder.Revision})
		}
	}
	entries, err := s.Repository.FileBrowserExportEntries(ctx)
	if err != nil {
		return out, err
	}
	var bytes int64
	for _, entry := range entries {
		prefix, err := resolve(parent(entry.FolderID), map[string]bool{})
		if err != nil {
			return out, err
		}
		if prefix == nil {
			continue
		}
		name, err := validName(entry.Name)
		if err != nil {
			return out, err
		}
		original, err := s.Repository.Resource(ctx, entry.ID)
		if err != nil {
			return out, err
		}
		if !(protocol.LibraryContent{Entry: entry, Original: original}).MatchesOriginal() {
			return out, fault.New(503, "resource_receipt_mismatch", "文件展示与原件回执不匹配")
		}
		if original.ByteSize < 0 || original.ByteSize > 256<<20 || bytes > (256<<20)-original.ByteSize {
			return out, fault.New(413, "archive_capacity", "单次归档的原件合计不能超过 256 MB")
		}
		bytes += original.ByteSize
		out.Members = append(out.Members, protocol.LibraryExportMember{Path: unique(path.Join(*prefix, name)), ID: entry.ID, Revision: entry.Revision, Original: &original})
	}
	if len(out.Members) > 5000 {
		return out, fault.New(413, "archive_capacity", "单次归档不能超过 5000 项")
	}
	raw, err := json.Marshal(struct {
		FolderID string
		Members  []protocol.LibraryExportMember
	}{out.FolderID, out.Members})
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(raw)
	out.Fingerprint = hex.EncodeToString(digest[:])
	return out, nil
}
