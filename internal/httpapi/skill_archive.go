package httpapi

import (
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/internal/archiveio"
)

func (b Business) installSkillArchive(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations/skills", "/v1/applications/{application}/integrations/skills"} {
		mux.HandleFunc("GET "+prefix+"/{id}/versions/{version}/content", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, service, err := b.integrationConfiguration(r)
			if err != nil {
				return err
			}
			id, version := r.PathValue("id"), r.PathValue("version")
			file, err := t.Integrations.SkillArchive(r.Context(), id, version)
			if err != nil {
				return err
			}
			defer file.Close()
			defer os.Remove(file.Name())
			digest, err := archiveio.Digest(r.Context(), file)
			if err != nil {
				return err
			}
			if err = service.Authorize(r.Context()); err != nil {
				return err
			}
			if _, err = t.Integrations.SkillVersion(r.Context(), id, version); err != nil {
				return err
			}
			name := "skill-" + id + "-" + version + ".zip"
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
			w.Header().Set("X-FPL-File-SHA256", digest)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			// A whole verified receipt is needed by the service SDK, not a range.
			w.Header().Set("Accept-Ranges", "none")
			clone := r.Clone(r.Context())
			clone.Header = r.Header.Clone()
			clone.Header.Del("Range")
			http.ServeContent(w, clone, name, time.Time{}, file)
			return nil
		}))
	}
}
