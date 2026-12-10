package apphost

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"
)

type coreMediaAuthority interface {
	BeginUpload(context.Context, string, string, string, int64) (client.UploadProgress, error)
	AppendUpload(context.Context, string, string, int64, []byte) (client.UploadProgress, error)
	FinishUpload(context.Context, string, string) (protocol.Resource, error)
	AbortUpload(context.Context, string, string) (bool, error)
	ResourceChunk(context.Context, string, string, int64, int) (client.ResourceChunk, error)
}

func (h *Host) coreMediaEndpoint(next func(http.ResponseWriter, *http.Request, Principal, coreMediaAuthority) error) http.HandlerFunc {
	return endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(coreMediaAuthority)
		if !ok {
			return fault.New(503, "core_resources_unavailable", "Core 媒体接口未连接")
		}
		if h.cfg.Editors != nil {
			done, err := h.cfg.Editors.admit(p, r)
			if err != nil {
				return err
			}
			defer done()
		}
		return next(w, r, p, core)
	})
}
func (h *Host) installCoreMedia(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/core/resources", h.coreMediaEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreMediaAuthority) error {
		r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				return fault.New(413, "resource_too_large", "单次上传上限为 512 MB")
			}
			return fault.New(422, "validation", "无法读取上传文件")
		}
		defer r.MultipartForm.RemoveAll()
		file, header, err := r.FormFile("file")
		if err != nil {
			return fault.New(422, "validation", "请选择一个输入文件")
		}
		defer file.Close()
		media := header.Header.Get("Content-Type")
		if media == "" {
			media = "application/octet-stream"
		}
		upload, err := core.BeginUpload(r.Context(), p.Token, header.Filename, media, header.Size)
		if err != nil {
			return err
		}
		finishing := false
		defer func() {
			if !finishing {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
				defer cancel()
				_, _ = core.AbortUpload(ctx, p.Token, upload.ID)
			}
		}()
		if upload.ID == "" || upload.Offset != 0 {
			return fault.New(503, "resource_upload_unconfirmed", "上传初始回执未确认")
		}
		buffer := make([]byte, 1<<20)
		var offset int64
		for {
			n, readErr := file.Read(buffer)
			if n > 0 {
				if err = p.Refresh(r.Context()); err != nil {
					return err
				}
				progress, appendErr := core.AppendUpload(r.Context(), p.Token, upload.ID, offset, buffer[:n])
				if appendErr != nil {
					return appendErr
				}
				if progress.ID != upload.ID || progress.Offset != offset+int64(n) {
					return fault.New(503, "resource_upload_unconfirmed", "上传分段回执未确认")
				}
				offset = progress.Offset
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return readErr
			}
			if n == 0 {
				return fault.New(503, "resource_upload_unconfirmed", "文件读取未完成")
			}
		}
		if offset != header.Size {
			return fault.New(422, "validation", "上传文件大小不一致")
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		// A lost finish response may already have published the resource. Never
		// destroy its original upload record or replay a replacement automatically.
		finishing = true
		result, err := core.FinishUpload(r.Context(), p.Token, upload.ID)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET /v1/core/resources/{id}/content", h.coreMediaEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreMediaAuthority) error {
		id := r.PathValue("id")
		var offset int64
		var original protocol.Resource
		started := false
		fail := func(err error) error {
			if started {
				return nil
			}
			return err
		}
		for {
			chunk, err := core.ResourceChunk(r.Context(), p.Token, id, offset, 1<<20)
			if err != nil {
				return fail(err)
			}
			if chunk.ID != id || (chunk.ApplicationID != h.cfg.Core.ApplicationID() && chunk.ApplicationID != "core") {
				return fail(fault.New(404, "not_found", "资源不存在"))
			}
			data, err := base64.StdEncoding.Strict().DecodeString(chunk.Data)
			if err != nil || chunk.Offset != offset || chunk.NextOffset != offset+int64(len(data)) || chunk.NextOffset > chunk.ByteSize || chunk.ByteSize < 0 || len(data) > 1<<20 || (!chunk.EOF && len(data) == 0) || chunk.EOF != (chunk.NextOffset == chunk.ByteSize) {
				return fail(fault.New(503, "resource_content_invalid", "资源分段校验失败"))
			}
			if started && (chunk.Resource != original) {
				return nil
			}
			if err = p.Refresh(r.Context()); err != nil {
				return fail(err)
			}
			if !started {
				original = chunk.Resource
				media := chunk.MIMEType
				if _, _, err := mime.ParseMediaType(media); err != nil {
					media = "application/octet-stream"
				}
				w.Header().Set("Content-Type", media)
				w.Header().Set("Content-Length", strconv.FormatInt(chunk.ByteSize, 10))
				w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": chunk.Name}))
				w.Header().Set("Content-Security-Policy", "sandbox")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(200)
				started = true
			}
			if _, err = w.Write(data); err != nil {
				return nil
			}
			offset = chunk.NextOffset
			if chunk.EOF {
				return nil
			}
		}
	}))
}
