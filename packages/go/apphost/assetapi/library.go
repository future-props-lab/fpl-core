// Package assetapi exposes the application's own Assets component through Core-backed identity.
package assetapi

import (
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
	"github.com/google/uuid"
)

type Library struct {
	Store          *assets.Store
	MaxUploadBytes int64
	Projects       ProjectLibrary
	IdentityScope  assets.ProjectScope
}

func wrap(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := next(w, r); err != nil {
			fault.WriteProblem(w, r, err)
		}
	}
}
func owner(r *http.Request, writing bool) (string, error) {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return "", err
	}
	if !slices.Contains(p.Actor.Scopes, "studio:private_read") || (writing && !slices.Contains(p.Actor.Scopes, "studio:write")) {
		return "", fault.New(403, "forbidden", "当前授权不能操作文件")
	}
	return p.OwnerID, nil
}
func pointer(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
func ordinary(r *http.Request) error {
	if r.URL.Query().Get("project_id") != "" {
		return fault.New(409, "scope_mismatch", "项目文件需要通过所属项目入口管理")
	}
	return nil
}
func (a Library) Install(mux *http.ServeMux) {
	a.installContentIdentities(mux)
	mux.HandleFunc("GET /v1/file-uploads/{request}", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, false)
		if err != nil {
			return err
		}
		project := r.URL.Query().Get("project_id")
		if project == "" {
			return fault.New(422, "validation_error", "需要明确项目范围")
		}
		if a.Projects == nil {
			return projectUnavailable()
		}
		fresh, err := projectFresh(r)
		if err != nil {
			return err
		}
		status, err := a.Projects.ProjectUploadReceipt(r.Context(), id, project, r.PathValue("request"), fresh)
		if err != nil {
			return err
		}
		if err = fresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, status)
		return nil
	}))
	mux.HandleFunc("POST /v1/files/svg/preview", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := owner(r, false); err != nil {
			return err
		}
		input, err := jsonio.Decode[struct {
			SVG string `json:"svg"`
		}](w, r, (4<<20)+64)
		if err != nil {
			return err
		}
		result, err := mediafile.NormalizeSVG(input.SVG)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("DELETE /v1/files/{asset}", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, true)
		if err != nil {
			return err
		}
		revision, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
		if err != nil || revision < 0 {
			return fault.New(422, "validation_error", "需要有效的文件修订版本")
		}
		if err := a.Store.DeleteLibraryFile(r.Context(), id, r.PathValue("asset"), revision); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"deleted": true})
		return nil
	}))
	mux.HandleFunc("DELETE /v1/file-folders/{folder}", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, true)
		if err != nil {
			return err
		}
		revision, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
		if err != nil || revision < 0 {
			return fault.New(422, "validation_error", "需要有效的文件夹修订版本")
		}
		if err := a.Store.DeleteLibraryFolder(r.Context(), id, r.PathValue("folder"), revision); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]bool{"deleted": true})
		return nil
	}))
	mux.HandleFunc("POST /v1/files", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, true)
		if err != nil {
			return err
		}
		maximum := a.MaxUploadBytes
		if maximum <= 0 {
			maximum = 200 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, maximum+(1<<20))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			return fault.New(413, "invalid_upload", "文件上传无效或超过大小限制")
		}
		defer r.MultipartForm.RemoveAll()
		if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["upload"]) != 1 {
			return fault.New(422, "validation_error", "需要一份上传文件")
		}
		for key, values := range r.MultipartForm.Value {
			if len(values) != 1 || (key != "project_id" && key != "folder_id" && key != "display_name") {
				return fault.New(422, "validation_error", "上传字段无效")
			}
		}
		file, header, err := r.FormFile("upload")
		if err != nil {
			return fault.New(422, "invalid_upload", "上传文件不可用")
		}
		defer file.Close()
		request := r.Header.Get("X-FPL-Operation-ID")
		if request == "" {
			request = uuid.NewString()
		}
		w.Header().Set("X-FPL-Operation-ID", request)
		if project := r.FormValue("project_id"); project != "" {
			if a.Projects == nil {
				return projectUnavailable()
			}
			fresh, err := projectFresh(r)
			if err != nil {
				return err
			}
			out, err := a.Projects.UploadProject(r.Context(), id, project, ProjectUpload{RequestID: request, Filename: header.Filename, MIME: header.Header.Get("Content-Type"), DisplayName: r.FormValue("display_name"), FolderID: pointer(r.FormValue("folder_id")), Source: file, ByteSize: header.Size, MaxBytes: maximum}, fresh)
			if err != nil {
				return err
			}
			if err = fresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(file, maximum+1))
		if err != nil {
			return err
		}
		out, err := a.Store.UploadLibrary(r.Context(), id, assets.Upload{RequestID: request, Filename: header.Filename, MIME: header.Header.Get("Content-Type"), DisplayName: r.FormValue("display_name"), FolderID: pointer(r.FormValue("folder_id")), Data: data, MaxBytes: maximum})
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET /v1/files", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, false)
		if err != nil {
			return err
		}
		include := false
		if value := r.URL.Query().Get("include_svg"); value != "" {
			if r.URL.Query().Get("project_id") != "" {
				include, err = projectBoolean(value)
			} else {
				include, err = strconv.ParseBool(value)
			}
			if err != nil {
				return fault.New(422, "validation_error", "include_svg 必须为布尔值")
			}
		}
		query := assets.LibraryQuery{FolderID: pointer(r.URL.Query().Get("folder_id")), Query: r.URL.Query().Get("query"), Kind: r.URL.Query().Get("media_kind"), Sort: r.URL.Query().Get("sort"), IncludeSVG: include}
		var files []assets.File
		if project := r.URL.Query().Get("project_id"); project != "" {
			if a.Projects == nil {
				return projectUnavailable()
			}
			references := true
			if value := r.URL.Query().Get("include_references"); value != "" {
				references, err = projectBoolean(value)
				if err != nil {
					return fault.New(422, "validation_error", "include_references 必须为布尔值")
				}
			}
			fresh, e := projectFresh(r)
			if e != nil {
				return e
			}
			files, err = a.Projects.ProjectFiles(r.Context(), id, project, query, references, fresh)
			if err == nil {
				err = fresh(r.Context())
			}
		} else {
			files, err = a.Store.Library(r.Context(), id, query)
		}
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": files})
		return nil
	}))
	mux.HandleFunc("PATCH /v1/files/{asset}", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, true)
		if err != nil {
			return err
		}
		in, err := jsonio.Decode[assets.FilePatch](w, r, 16384)
		if err != nil {
			return err
		}
		out, err := a.Store.PatchLibraryFile(r.Context(), id, r.PathValue("asset"), in)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("GET /v1/file-folders", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, false)
		if err != nil {
			return err
		}
		var folders []assets.Folder
		if project := r.URL.Query().Get("project_id"); project != "" {
			if a.Projects == nil {
				return projectUnavailable()
			}
			fresh, e := projectFresh(r)
			if e != nil {
				return e
			}
			folders, err = a.Projects.ProjectFolders(r.Context(), id, project, fresh)
			if err == nil {
				err = fresh(r.Context())
			}
		} else {
			folders, err = a.Store.Folders(r.Context(), id)
		}
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": folders})
		return nil
	}))
	mux.HandleFunc("POST /v1/file-folders", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, true)
		if err != nil {
			return err
		}
		in, err := jsonio.Decode[struct {
			Scope   string  `json:"scope"`
			Project *string `json:"project_id"`
			Parent  *string `json:"parent_id"`
			Name    string  `json:"name"`
		}](w, r, 16384)
		if err != nil {
			return err
		}
		if in.Scope != "library" || in.Project != nil {
			return fault.New(409, "scope_mismatch", "项目文件夹需要通过所属项目入口管理")
		}
		out, err := a.Store.CreateLibraryFolder(r.Context(), id, in.Name, in.Parent)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("PATCH /v1/file-folders/{folder}", wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := owner(r, true)
		if err != nil {
			return err
		}
		in, err := jsonio.Decode[assets.FolderPatch](w, r, 16384)
		if err != nil {
			return err
		}
		out, err := a.Store.PatchLibraryFolder(r.Context(), id, r.PathValue("folder"), in)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
