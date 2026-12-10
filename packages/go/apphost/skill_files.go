package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
)

type skillReadAuthority interface {
	ReadSkill(context.Context, string, protocol.SkillRead) (json.RawMessage, error)
	SkillMedia(context.Context, string, string, string, string) (*http.Response, error)
}

func (h *Host) installSkillReads(mux *http.ServeMux) {
	h.installSkillArchive(mux)
	h.installSkillUploads(mux)
	for _, prefix := range []string{"/v1/integrations/skills", "/v1/core/integrations/skills"} {
		for _, route := range []struct{ suffix, view string }{{"/versions", "versions"}, {"/versions/{version}", "version"}, {"/versions/{version}/files", "files"}, {"/versions/{version}/files/content", "text"}, {"/versions/{version}/skill-md", "markdown"}} {
			mux.HandleFunc("GET "+prefix+"/{id}"+route.suffix, endpoint(func(w http.ResponseWriter, r *http.Request) error {
				p, err := h.authenticate(r)
				if err != nil {
					return err
				}
				if p.plugin != nil || p.peer != nil {
					return fault.New(403, "browser_session_required", "Skill 读取需要原应用浏览器")
				}
				core, ok := h.cfg.Core.(skillReadAuthority)
				if !ok {
					return fault.New(503, "core_integrations_unavailable", "Core Skill 读取端口未连接")
				}
				out, err := core.ReadSkill(r.Context(), p.Token, protocol.SkillRead{ID: r.PathValue("id"), Version: r.PathValue("version"), Path: r.URL.Query().Get("path"), View: route.view})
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
		mux.HandleFunc("GET "+prefix+"/{id}/versions/{version}/files/media", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			if p.plugin != nil || p.peer != nil {
				return fault.New(403, "browser_session_required", "Skill 图片需要原应用浏览器")
			}
			core, ok := h.cfg.Core.(skillReadAuthority)
			if !ok {
				return fault.New(503, "core_integrations_unavailable", "Core Skill 图片端口未连接")
			}
			relative := r.URL.Query().Get("path")
			response, err := core.SkillMedia(r.Context(), p.Token, r.PathValue("id"), r.PathValue("version"), relative)
			if err != nil {
				return err
			}
			defer response.Body.Close()
			if response.ContentLength < 0 || response.ContentLength > 8<<20 {
				return fault.New(422, "skill_file_too_large", "Skill 图片超过大小限制")
			}
			media := response.Header.Get("Content-Type")
			if media != "image/png" && media != "image/jpeg" && media != "image/webp" && media != "image/gif" {
				return fault.New(503, "invalid_skill_receipt", "Skill 图片媒体回执无效")
			}
			data, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			if int64(len(data)) != response.ContentLength || hex.EncodeToString(sum[:]) != response.Header.Get("X-FPL-File-SHA256") {
				return fault.New(503, "invalid_skill_receipt", "Skill 图片内容校验失败")
			}
			if _, err = core.ReadSkill(r.Context(), p.Token, protocol.SkillRead{ID: r.PathValue("id"), Version: r.PathValue("version"), View: "version"}); err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			w.Header().Set("Content-Type", media)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": path.Base(relative)}))
			w.Header().Set("Content-Security-Policy", "sandbox")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			_, err = w.Write(data)
			return err
		}))
	}
}
