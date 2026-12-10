package assetapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sourcevalue"
	"io"
	"net/http"
)

// ProjectLibrary is supplied by the application that owns the project. Core
// authenticates the HTTP actor but never discovers a provider database or rules.
type ProjectUploadStatus struct {
	RequestID string       `json:"request_id"`
	State     string       `json:"state"`
	File      *assets.File `json:"file,omitempty"`
}
type ProjectLibrary interface {
	ProjectUploadReceipt(context.Context, string, string, string, func(context.Context) error) (ProjectUploadStatus, error)
	ProjectFiles(context.Context, string, string, assets.LibraryQuery, bool, func(context.Context) error) ([]assets.File, error)
	ProjectFolders(context.Context, string, string, func(context.Context) error) ([]assets.Folder, error)
	UploadProject(context.Context, string, string, ProjectUpload, func(context.Context) error) (assets.File, error)
}

// Source is borrowed for this request. Implementations must stream and retain
// their own confirmed original before returning; no multipart path is authority.
type ProjectUpload struct {
	RequestID, Filename, MIME, DisplayName string
	FolderID                               *string
	Source                                 io.ReaderAt
	ByteSize, MaxBytes                     int64
}

func projectUnavailable() error {
	return fault.New(503, "project_files_unavailable", "项目文件提供方尚未连接")
}
func projectFresh(r *http.Request) (func(context.Context) error, error) {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return nil, err
	}
	return p.Refresh, nil
}

// New project routes retain the Source query bool coercion (on/off, yes/no).
func projectBoolean(value string) (bool, error) {
	out, ok := sourcevalue.Bool(value)
	if !ok {
		return false, fault.New(422, "validation_error", "筛选开关必须为布尔值")
	}
	return out, nil
}
