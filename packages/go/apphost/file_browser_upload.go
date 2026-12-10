package apphost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"io"
	"net/http"
)

type fileUploadAuthority interface {
	BeginUpload(context.Context, string, string, string, int64) (protocol.UploadProgress, error)
	AppendUpload(context.Context, string, string, int64, []byte) (protocol.UploadProgress, error)
	UploadStatus(context.Context, string, string) (protocol.UploadProgress, error)
	FinishUpload(context.Context, string, string) (protocol.Resource, error)
	AbortUpload(context.Context, string, string) (bool, error)
}

func fileUploadParams[T any](raw json.RawMessage) (T, error) {
	var out T
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF {
		return out, fault.New(422, "invalid_request", "文件上传参数无效")
	}
	return out, nil
}
func (h *Host) installFileBrowserUploads(mux *http.ServeMux) {
	// This is a finite file-transfer adapter. Browser callers cannot select a
	// Core identity, arbitrary RPC, provider credential, or another app's upload.
	mux.HandleFunc("POST /v1/core/rpc", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}](w, r, 2<<20)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(fileUploadAuthority)
		if !ok {
			return fault.New(503, "core_upload_unavailable", "Core 文件上传接口未连接")
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		var result any
		switch input.Method {
		case "resource.upload.begin":
			q, e := fileUploadParams[struct {
				Name string           `json:"name"`
				MIME string           `json:"mime_type"`
				Size jsonio.Integer64 `json:"byte_size"`
			}](input.Params)
			if e != nil {
				return e
			}
			result, err = core.BeginUpload(r.Context(), p.Token, q.Name, q.MIME, int64(q.Size))
		case "resource.upload.append":
			q, e := fileUploadParams[struct {
				ID     string           `json:"id"`
				Offset jsonio.Integer64 `json:"offset"`
				Data   string           `json:"data_base64"`
			}](input.Params)
			if e != nil {
				return e
			}
			data, e := base64.StdEncoding.Strict().DecodeString(q.Data)
			if e != nil || len(data) > 1<<20 {
				return fault.New(422, "invalid_request", "文件分段编码或大小无效")
			}
			result, err = core.AppendUpload(r.Context(), p.Token, q.ID, int64(q.Offset), data)
		case "resource.upload.status", "resource.upload.finish", "resource.upload.abort":
			q, e := fileUploadParams[struct {
				ID string `json:"id"`
			}](input.Params)
			if e != nil {
				return e
			}
			switch input.Method {
			case "resource.upload.status":
				result, err = core.UploadStatus(r.Context(), p.Token, q.ID)
			case "resource.upload.finish":
				result, err = core.FinishUpload(r.Context(), p.Token, q.ID)
			default:
				var aborted bool
				aborted, err = core.AbortUpload(r.Context(), p.Token, q.ID)
				result = map[string]bool{"aborted": aborted}
			}
		default:
			return fault.New(403, "forbidden", "此浏览器接口只允许文件分段上传操作")
		}
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
