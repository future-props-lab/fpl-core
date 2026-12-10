package apphost

import (
	"context"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/internal/archiveio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type skillArchiveAuthority interface {
	skillReadAuthority
	SkillArchive(context.Context, string, string, string) (*http.Response, error)
}

func (h *Host) installSkillArchive(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations/skills", "/v1/core/integrations/skills"} {
		mux.HandleFunc("GET "+prefix+"/{id}/versions/{version}/content", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			if p.plugin != nil || p.peer != nil {
				return fault.New(403, "browser_session_required", "Skill 下载需要原应用浏览器")
			}
			core, ok := h.cfg.Core.(skillArchiveAuthority)
			if !ok {
				return fault.New(503, "core_integrations_unavailable", "Core Skill 下载端口未连接")
			}
			id, version := r.PathValue("id"), r.PathValue("version")
			response, err := core.SkillArchive(r.Context(), p.Token, id, version)
			if err != nil {
				return err
			}
			defer response.Body.Close()
			if response.Header.Get("Content-Type") != "application/zip" {
				return fault.New(503, "invalid_archive_receipt", "Skill 归档媒体回执无效")
			}
			file, err := archiveio.Receive(r.Context(), response.Body, response.ContentLength, response.Header.Get("X-FPL-File-SHA256"), 104<<20)
			if err != nil {
				return err
			}
			defer file.Close()
			defer os.Remove(file.Name())
			if _, err = core.ReadSkill(r.Context(), p.Token, protocol.SkillRead{ID: id, Version: version, View: "version"}); err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			name := "skill-" + id + "-" + version + ".zip"
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("ETag", `"`+response.Header.Get("X-FPL-File-SHA256")+`"`)
			http.ServeContent(w, r, name, time.Time{}, file)
			return nil
		}))
	}
}
