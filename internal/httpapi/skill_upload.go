package httpapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrationshttp"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (b Business) installSkillUploads(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations/skills", "/v1/applications/{application}/integrations/skills"} {
		for _, suffix := range []string{"", "/{id}/versions"} {
			mux.HandleFunc("POST "+prefix+suffix, handle(func(w http.ResponseWriter, r *http.Request) error {
				t, configuration, err := b.integrationConfiguration(r)
				if err != nil {
					return err
				}
				staged, err := integrationshttp.ReadSkillUpload(w, r, r.PathValue("id"))
				if err != nil {
					return err
				}
				defer staged.Close()
				service := integrations.SkillUploads{Repository: t.Integrations, Authorize: configuration.Authorize}
				out, err := service.Upload(r.Context(), staged.Metadata, staged.File, staged.Bytes)
				if err != nil {
					return err
				}
				status := 200
				if staged.Metadata.ID == "" {
					status = 201
				}
				jsonio.Write(w, status, out)
				return nil
			}))
		}
	}
}
