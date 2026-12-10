// Package filebrowser projects account-owned resource facts into the public file hierarchy.
package filebrowser

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"sort"
	"strings"
)

// Repository never exposes a database or filesystem path to consumers.
type Repository interface {
	FileBrowserEntries(context.Context) ([]protocol.LibraryEntry, error)
	FileBrowserFolders(context.Context) ([]protocol.LibraryFolder, error)
}
type Service struct{ Repository Repository }

func kind(mime string) string {
	prefix, _, _ := strings.Cut(mime, "/")
	if prefix == "image" || prefix == "audio" || prefix == "video" {
		return prefix
	}
	if mime == "application/pdf" {
		return "pdf"
	}
	if prefix == "text" || mime == "application/json" || mime == "application/xml" {
		return "text"
	}
	return "file"
}
func parent(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
func date(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
func (s Service) Folders(ctx context.Context) ([]protocol.LibraryFolder, error) {
	return s.Repository.FileBrowserFolders(ctx)
}
func (s Service) Page(ctx context.Context, q protocol.LibraryQuery) (protocol.LibraryPage, error) {
	out := protocol.LibraryPage{Items: []protocol.LibraryEntry{}, Folders: []protocol.LibraryFolder{}, Breadcrumbs: []protocol.LibraryFolder{}}
	if err := q.Validate(); err != nil {
		return out, err
	}
	folders, err := s.Repository.FileBrowserFolders(ctx)
	if err != nil {
		return out, err
	}
	byID := map[string]protocol.LibraryFolder{}
	for _, folder := range folders {
		if _, duplicate := byID[folder.ID]; duplicate {
			return out, fault.New(503, "library_corrupt", "文件夹身份重复")
		}
		byID[folder.ID] = folder
	}
	current := q.FolderID
	seen := map[string]bool{}
	for current != "" {
		if seen[current] {
			return out, fault.New(503, "library_corrupt", "文件夹关系存在循环")
		}
		seen[current] = true
		folder, ok := byID[current]
		if !ok {
			return out, fault.New(404, "not_found", "文件夹不存在")
		}
		out.Breadcrumbs = append([]protocol.LibraryFolder{folder}, out.Breadcrumbs...)
		current = parent(folder.ParentID)
	}
	needle := textutil.Fold(textutil.Trim(q.Search))
	for _, folder := range folders {
		if (needle != "" && strings.Contains(textutil.Fold(folder.Name), needle)) || (needle == "" && parent(folder.ParentID) == q.FolderID) {
			out.Folders = append(out.Folders, folder)
		}
	}
	entries, err := s.Repository.FileBrowserEntries(ctx)
	if err != nil {
		return out, err
	}
	for _, entry := range entries {
		entry.MediaKind = kind(entry.MIMEType)
		if needle == "" && parent(entry.FolderID) != q.FolderID {
			continue
		}
		if needle != "" && !strings.Contains(textutil.Fold(entry.Name), needle) {
			continue
		}
		if q.Kind != "all" && entry.MediaKind != q.Kind {
			continue
		}
		out.Items = append(out.Items, entry)
	}
	if q.Kind != "all" {
		out.Folders = []protocol.LibraryFolder{}
	}
	sort.SliceStable(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		switch q.Sort {
		case "name":
			if textutil.Fold(a.Name) == textutil.Fold(b.Name) {
				return a.ID < b.ID
			}
			return textutil.Fold(a.Name) < textutil.Fold(b.Name)
		case "size":
			if a.ByteSize == b.ByteSize {
				return a.ID > b.ID
			}
			return a.ByteSize > b.ByteSize
		default:
			return date(a.UpdatedAt) > date(b.UpdatedAt)
		}
	})
	sort.SliceStable(out.Folders, func(i, j int) bool {
		a, b := out.Folders[i], out.Folders[j]
		if q.Sort == "updated" {
			if date(a.UpdatedAt) != date(b.UpdatedAt) {
				return date(a.UpdatedAt) > date(b.UpdatedAt)
			}
			return textutil.Fold(a.Name) > textutil.Fold(b.Name)
		}
		if textutil.Fold(a.Name) == textutil.Fold(b.Name) {
			return a.ID < b.ID
		}
		return textutil.Fold(a.Name) < textutil.Fold(b.Name)
	})
	out.FileCount = len(out.Items)
	out.FolderCount = len(out.Folders)
	if q.After != "" {
		index := -1
		for i, entry := range out.Items {
			if entry.ID == q.After {
				index = i
				break
			}
		}
		if index < 0 {
			return out, fault.New(409, "revision_conflict", "文件列表已变化，请返回第一页")
		}
		out.Items = out.Items[index+1:]
	}
	if len(out.Items) > q.Limit {
		id := out.Items[q.Limit-1].ID
		out.NextCursor = &id
		out.Items = out.Items[:q.Limit]
	}
	return out, nil
}
