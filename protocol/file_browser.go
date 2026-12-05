package protocol

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"net/url"
	"strconv"
	"unicode/utf8"
)

// FileProjectSummary is supplied by the application's authoritative repository.
type FileProjectSummary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
type LibraryFolder struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parent_id"`
	Name      string  `json:"name"`
	Revision  int64   `json:"revision"`
	UpdatedAt *string `json:"updated_at"`
}
type LibraryEntry struct {
	Resource
	FolderID  *string        `json:"folder_id"`
	Source    *string        `json:"source"`
	Metadata  map[string]any `json:"metadata"`
	Revision  int64          `json:"revision"`
	UpdatedAt *string        `json:"updated_at"`
	MediaKind string         `json:"media_kind"`
}
type LibraryPage struct {
	Items       []LibraryEntry  `json:"items"`
	Folders     []LibraryFolder `json:"folders"`
	Breadcrumbs []LibraryFolder `json:"breadcrumbs"`
	NextCursor  *string         `json:"next_cursor"`
	FolderCount int             `json:"folder_count"`
	FileCount   int             `json:"file_count"`
}
type LibraryQuery struct {
	FolderID string `json:"folder_id"`
	After    string `json:"after"`
	Search   string `json:"search"`
	Limit    int    `json:"limit"`
	Kind     string `json:"kind"`
	Sort     string `json:"sort"`
}

func ParseLibraryQuery(values url.Values) (LibraryQuery, error) {
	q := LibraryQuery{FolderID: values.Get("folder_id"), After: values.Get("after"), Search: values.Get("search"), Limit: 100, Kind: values.Get("kind"), Sort: values.Get("sort")}
	if q.Kind == "" {
		q.Kind = "all"
	}
	if q.Sort == "" {
		q.Sort = "updated"
	}
	if values.Has("limit") {
		n, err := strconv.Atoi(values.Get("limit"))
		if err != nil {
			return q, fault.New(422, "validation", "文件分页无效")
		}
		q.Limit = n
	}
	return q, q.Validate()
}
func (q LibraryQuery) Validate() error {
	validKind := map[string]bool{"all": true, "image": true, "video": true, "audio": true, "pdf": true, "text": true, "file": true}
	if q.Limit < 1 || q.Limit > 200 || utf8.RuneCountInString(q.Search) > 200 || len(q.FolderID) > 200 || len(q.After) > 200 || !validKind[q.Kind] || (q.Sort != "name" && q.Sort != "size" && q.Sort != "updated") {
		return fault.New(422, "validation", "文件查询范围无效")
	}
	return nil
}
