package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"mime"
	"net/http"
	"path"
	"strconv"
)

func (b Business) installSkillReads(mux *http.ServeMux) {
	b.installSkillArchive(mux)
	b.installSkillUploads(mux)
	for _, prefix := range []string{"/v1/integrations/skills", "/v1/applications/{application}/integrations/skills"} {
		for _, route := range []struct{ suffix, view string }{{"/versions", "versions"}, {"/versions/{version}", "version"}, {"/versions/{version}/files", "files"}, {"/versions/{version}/files/content", "text"}, {"/versions/{version}/skill-md", "markdown"}} {
			mux.HandleFunc("GET "+prefix+"/{id}"+route.suffix, handle(func(w http.ResponseWriter, r *http.Request) error {
				t, service, err := b.integrationConfiguration(r)
				if err != nil {
					return err
				}
				id, version := r.PathValue("id"), r.PathValue("version")
				var out any
				switch route.view {
				case "version":
					out, err = t.Integrations.SkillVersion(r.Context(), id, version)
				case "versions":
					out, err = t.Integrations.SkillVersions(r.Context(), id)
				case "files":
					out, err = t.Integrations.SkillFiles(r.Context(), id, version)
				case "text":
					out, err = t.Integrations.SkillText(r.Context(), id, version, r.URL.Query().Get("path"))
				case "markdown":
					value, e := t.Integrations.SkillMarkdown(r.Context(), id, version)
					err = e
					out = map[string]string{"version": value.Version, "content": value.Content}
				}
				if err != nil {
					return err
				}
				if err = service.Authorize(r.Context()); err != nil {
					return err
				}
				if _, err = t.Integrations.Record(r.Context(), "skills", id); err != nil {
					return err
				}
				if route.view != "versions" {
					if _, err = t.Integrations.SkillVersion(r.Context(), id, version); err != nil {
						return err
					}
				}
				jsonio.Write(w, 200, out)
				return nil
			}))
		}
		mux.HandleFunc("GET "+prefix+"/{id}/versions/{version}/files/media", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, service, err := b.integrationConfiguration(r)
			if err != nil {
				return err
			}
			relative := r.URL.Query().Get("path")
			data, media, err := t.Integrations.SkillImage(r.Context(), r.PathValue("id"), r.PathValue("version"), relative)
			if err != nil {
				return err
			}
			if err = service.Authorize(r.Context()); err != nil {
				return err
			}
			if _, err = t.Integrations.SkillVersion(r.Context(), r.PathValue("id"), r.PathValue("version")); err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			w.Header().Set("X-FPL-File-SHA256", hex.EncodeToString(sum[:]))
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
