package httpapi

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (b Business) assistantFileRecords(r *http.Request) (assistant.Records, error) {
	if application := r.PathValue("application"); application != "" {
		if err := b.Identity.applicationCredential(r, application); err != nil {
			return assistant.Records{}, err
		}
		if len(r.Header.Values("X-FPL-User-Session")) != 1 {
			return assistant.Records{}, fault.New(401, "unauthorized", "需要原应用浏览器会话")
		}
		token := r.Header.Get("X-FPL-User-Session")
		s, err := b.Identity.Store.Session(r.Context(), token, application)
		if err != nil {
			return assistant.Records{}, err
		}
		check := func(ctx context.Context) error {
			fresh, err := b.Identity.Store.Session(ctx, token, application)
			if err != nil {
				return err
			}
			if fresh.AccountID != s.AccountID {
				return fault.New(403, "forbidden", "助手账号已改变")
			}
			return b.Identity.Store.RequireApplicationBrowser(ctx, fresh)
		}
		if err = check(r.Context()); err != nil {
			return assistant.Records{}, err
		}
		a, err := b.Identity.Store.Account(r.Context(), s.AccountID)
		if err != nil {
			return assistant.Records{}, err
		}
		t, err := b.Tenants.Open(r.Context(), a)
		if err != nil {
			return assistant.Records{}, err
		}
		records, err := assistantRecords(t)
		return records.WithAuthorization(check), err
	}
	s, err := b.Identity.Current(r, false)
	if err != nil {
		return assistant.Records{}, err
	}
	if s.Kind != "browser" {
		return assistant.Records{}, fault.New(403, "browser_session_required", "会话文件需要浏览器身份")
	}
	t, err := b.tenant(r)
	if err != nil {
		return assistant.Records{}, err
	}
	records, err := assistantRecords(t)
	return records.WithAuthorization(b.assistantHTTPAuthorizer(r, t)), err
}

func (b Business) installAssistantFiles(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/amadeus/conversations/{conversation_id}", "/v1/applications/{application}/assistant/conversations/{conversation_id}"} {
		mux.HandleFunc("GET "+prefix+"/files/{kind}/{name}", handle(func(w http.ResponseWriter, r *http.Request) error {
			records, err := b.assistantFileRecords(r)
			if err != nil {
				return err
			}
			file, info, err := records.OpenFile(r.Context(), r.PathValue("conversation_id"), r.PathValue("kind"), r.PathValue("name"))
			if err != nil {
				return err
			}
			defer file.Close()
			// Revalidate after the complete hash/read, immediately before headers.
			if _, err = b.assistantFileRecords(r); err != nil {
				return err
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name}))
			w.Header().Set("Content-Length", strconv.FormatInt(info.Bytes, 10))
			w.Header().Set("X-FPL-File-SHA256", info.SHA256)
			_, err = io.Copy(w, io.LimitReader(file, info.Bytes))
			return err
		}))
	}
	mux.HandleFunc("POST /v1/applications/{application}/assistant/conversations/{conversation_id}/imports/{name}", handle(func(w http.ResponseWriter, r *http.Request) error {
		records, err := b.assistantFileRecords(r)
		if err != nil {
			return err
		}
		body := http.MaxBytesReader(w, r.Body, assistant.MaxWorkFileBytes+1)
		out, err := records.WriteFile(r.Context(), r.PathValue("conversation_id"), "imports", r.PathValue("name"), body, "")
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("POST /v1/amadeus/conversations/{conversation_id}/imports", handle(func(w http.ResponseWriter, r *http.Request) error {
		records, err := b.assistantFileRecords(r)
		if err != nil {
			return err
		}
		r.Body = http.MaxBytesReader(w, r.Body, assistant.MaxWorkFileBytes+(1<<20))
		part, name, err := httpguard.UploadPart(r, "upload")
		if err != nil {
			return err
		}
		defer part.Close()
		out, err := records.WriteFile(r.Context(), r.PathValue("conversation_id"), "imports", name, part, "")
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
