package httpapi

import (
	"fmt"
	"mime"
	"net/http"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (b Business) installResources(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/resources", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		rows, err := t.Store.Resources(r.Context())
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": rows})
		return nil
	}))
	mux.HandleFunc("GET /v1/resources/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		v, err := t.Store.Resource(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, v)
		return nil
	}))
	mux.HandleFunc("GET /v1/resources/{id}/content", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		v, err := t.Store.Resource(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		f, _, err := t.Resources.Content(r.Context(), v.ID)
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Type", v.MIMEType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.Name}))
		w.Header().Set("ETag", fmt.Sprintf(`"%s"`, v.SHA256))
		http.ServeContent(w, r, v.Name, time.Time{}, f)
		return nil
	}))
	mux.HandleFunc("POST /v1/resources", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		r.Body = http.MaxBytesReader(w, r.Body, 257<<20)
		reader, err := r.MultipartReader()
		if err != nil {
			return fault.New(422, "validation", "请使用 multipart 上传文件")
		}
		part, err := reader.NextPart()
		if err != nil {
			return fault.New(422, "validation", "请选择文件")
		}
		defer part.Close()
		if part.FileName() == "" {
			return fault.New(422, "validation", "需要文件上传字段")
		}
		media := part.Header.Get("Content-Type")
		if media == "" {
			media = "application/octet-stream"
		}
		result, err := t.Resources.Put(r.Context(), part, part.FileName(), media, "core", "")
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
