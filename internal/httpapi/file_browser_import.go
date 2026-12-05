package httpapi

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/internal/filebrowser"
	"github.com/future-props-lab/fpl-core/internal/filebrowserhttp"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// App streaming routes bind service credentials and the current audience
// session independently. The body cannot override either identity.
func (b Business) fileImportTenant(r *http.Request) (*tenants.Tenant, func(context.Context) error, error) {
	application := r.PathValue("application")
	if application == "" {
		t, err := b.tenant(r)
		if err != nil {
			return nil, nil, err
		}
		return t, func(ctx context.Context) error {
			fresh, err := b.tenant(r.WithContext(ctx))
			if err != nil {
				return err
			}
			if fresh.AccountID != t.AccountID {
				return fault.New(403, "forbidden", "文件账号已改变")
			}
			return nil
		}, nil
	}
	if len(r.Header.Values("X-FPL-User-Session")) != 1 {
		return nil, nil, fault.New(401, "unauthorized", "需要原应用会话")
	}
	token := r.Header.Get("X-FPL-User-Session")
	if err := b.Identity.applicationCredential(r, application); err != nil {
		return nil, nil, err
	}
	s, err := b.Identity.Store.Session(r.Context(), token, application)
	if err != nil {
		return nil, nil, err
	}
	check := func(ctx context.Context) error {
		if err := b.Identity.applicationCredential(r.WithContext(ctx), application); err != nil {
			return err
		}
		fresh, err := b.Identity.Store.Session(ctx, token, application)
		if err != nil {
			return err
		}
		if fresh.AccountID != s.AccountID {
			return fault.New(403, "forbidden", "文件账号已改变")
		}
		allowed, err := b.Identity.Store.HasGrant(ctx, fresh.AccountID, application)
		if err != nil {
			return err
		}
		if !allowed {
			return fault.New(403, "forbidden", "应用授权已撤销")
		}
		return nil
	}
	if err := check(r.Context()); err != nil {
		return nil, nil, err
	}
	a, err := b.Identity.Store.Account(r.Context(), s.AccountID)
	if err != nil {
		return nil, nil, err
	}
	t, err := b.Tenants.Open(r.Context(), a)
	return t, check, err
}
func (b Business) installFileBrowserImports(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/file-library", "/v1/applications/{application}/file-library"} {
		for _, kind := range []string{"directory", "archive"} {
			mux.HandleFunc("POST "+prefix+"/"+kind+"-imports", handle(func(w http.ResponseWriter, r *http.Request) error {
				t, check, err := b.fileImportTenant(r)
				if err != nil {
					return err
				}
				staged, err := filebrowserhttp.DecodeImport(w, r, kind)
				if err != nil {
					return err
				}
				defer staged.Close()
				out, err := (filebrowser.ImportService{Repository: t.Store, Resources: t.Resources, Authorize: check}).Run(r.Context(), staged.Batch)
				if err != nil {
					return err
				}
				if err = check(r.Context()); err != nil {
					return err
				}
				jsonio.Write(w, 200, out)
				return nil
			}))
		}
		mux.HandleFunc("GET "+prefix+"/imports/{request_id}", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, check, err := b.fileImportTenant(r)
			if err != nil {
				return err
			}
			out, err := t.Store.LibraryImportStatus(r.Context(), r.PathValue("request_id"))
			if err != nil {
				return err
			}
			if err = check(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
