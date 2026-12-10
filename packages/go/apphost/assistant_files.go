package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"
	"reflect"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const assistantFileLimit = 50 << 20

type assistantFileAuthority interface {
	assistantAuthority
	AssistantFileContent(context.Context, string, string, string, string) (*http.Response, error)
	ImportAssistantFile(context.Context, string, string, string, io.Reader) (protocol.AssistantWorkFile, error)
}

func (h *Host) installAssistantFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/amadeus/conversations/{conversation_id}/files/{kind}/{name}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		if p.plugin != nil || p.peer != nil {
			return fault.New(403, "browser_session_required", "会话文件需要原应用浏览器身份")
		}
		core, ok := h.cfg.Core.(assistantFileAuthority)
		if !ok {
			return fault.New(503, "core_assistant_unavailable", "Core 会话文件端口未连接")
		}
		id, kind, name := r.PathValue("conversation_id"), r.PathValue("kind"), r.PathValue("name")
		response, err := core.AssistantFileContent(r.Context(), p.Token, id, kind, name)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.ContentLength < 0 || response.ContentLength > assistantFileLimit {
			return fault.New(422, "file_too_large", "会话文件大小无效")
		}
		want := response.Header.Get("X-FPL-File-SHA256")
		if len(want) != 64 {
			return fault.New(503, "invalid_file_receipt", "Core 会话文件校验回执无效")
		}
		file, err := os.CreateTemp("", ".fpl-assistant-content-*")
		if err != nil {
			return err
		}
		defer file.Close()
		if err = os.Remove(file.Name()); err != nil {
			return err
		}
		digest := sha256.New()
		n, err := io.Copy(io.MultiWriter(file, digest), io.LimitReader(response.Body, assistantFileLimit+1))
		if err != nil {
			return err
		}
		if n != response.ContentLength || n > assistantFileLimit || hex.EncodeToString(digest.Sum(nil)) != want {
			return fault.New(409, "file_changed", "会话文件在读取期间已改变")
		}
		raw, err := core.Assistant(r.Context(), p.Token, "assistant.file-stat", protocol.AssistantRequest{ConversationID: id, FileKind: kind, FileName: name})
		if err != nil {
			return err
		}
		var current protocol.AssistantWorkFile
		if json.Unmarshal(raw, &current) != nil || !reflect.DeepEqual(current, protocol.AssistantWorkFile{Kind: kind, Name: name, Bytes: n, SHA256: want}) {
			return fault.New(409, "file_changed", "会话文件在发送前已改变")
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		if _, err = file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("ETag", `"`+want+`"`)
		http.ServeContent(w, r, name, time.Time{}, file)
		return nil
	}))
	mux.HandleFunc("POST /v1/amadeus/conversations/{conversation_id}/imports", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		if p.plugin != nil || p.peer != nil {
			return fault.New(403, "browser_session_required", "附件导入需要原应用浏览器身份")
		}
		core, ok := h.cfg.Core.(assistantFileAuthority)
		if !ok {
			return fault.New(503, "core_assistant_unavailable", "Core 会话文件端口未连接")
		}
		r.Body = http.MaxBytesReader(w, r.Body, assistantFileLimit+(1<<20))
		part, name, err := httpguard.UploadPart(r, "upload")
		if err != nil {
			return err
		}
		defer part.Close()
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		out, err := core.ImportAssistantFile(r.Context(), p.Token, r.PathValue("conversation_id"), name, part)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
