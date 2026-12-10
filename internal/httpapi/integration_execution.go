package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/integrationrun"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/google/uuid"
)

// Background authorization retains only the canonical account, audience and
// opaque session digest. It neither captures HTTP/CSRF tokens nor reopens a
// tenant while the owning account lifecycle is joining its managers.
func (b Business) integrationExecution(r *http.Request) (*tenants.Tenant, integrationrun.Authority, error) {
	ctx := r.Context()
	var session identity.Session
	var err error
	app := r.PathValue("application")
	if app == "" {
		session, err = b.Identity.Current(r, false)
	} else {
		if len(r.Header.Values("X-FPL-User-Session")) != 1 {
			return nil, integrationrun.Authority{}, fault.New(401, "unauthorized", "需要原应用会话")
		}
		if err = b.Identity.applicationCredential(r, app); err != nil {
			return nil, integrationrun.Authority{}, err
		}
		session, err = b.Identity.Store.Session(ctx, r.Header.Get("X-FPL-User-Session"), app)
	}
	if err != nil {
		return nil, integrationrun.Authority{}, err
	}
	if session.Kind != "browser" {
		return nil, integrationrun.Authority{}, fault.New(403, "browser_session_required", "集成执行需要原浏览器会话，请重新登录")
	}
	store, account, audience, digest, role := b.Identity.Store, session.AccountID, session.Audience, session.Digest, session.Role
	actor := protocol.Actor{UserID: account, PlatformRole: role, AuthKind: "session", SessionID: &digest, Scopes: []string{"studio:private_read"}, Purpose: "studio"}
	authorize := func(ctx context.Context) error {
		_, err := store.BrowserActor(ctx, audience, actor)
		return err
	}
	authority := integrationrun.Authority{CredentialID: digest, Authorize: authorize}
	if err = authorize(ctx); err != nil {
		return nil, authority, err
	}
	owner, err := store.Account(ctx, account)
	if err != nil {
		return nil, authority, err
	}
	t, err := b.Tenants.Open(ctx, owner)
	if err != nil {
		return nil, authority, err
	}
	if t.IntegrationJobs == nil {
		return nil, authority, fault.New(503, "integration_executor_unavailable", "集成后台尚未装配")
	}
	return t, authority, nil
}

func (b Business) installIntegrationExecution(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations", "/v1/applications/{application}/integrations"} {
		for _, kind := range []string{"tool-apis", "mcp"} {
			for _, operation := range []string{"validate", "call"} {
				mux.HandleFunc("POST "+prefix+"/"+kind+"/{id}/"+operation, handle(func(w http.ResponseWriter, r *http.Request) error {
					t, authority, err := b.integrationExecution(r)
					if err != nil {
						return err
					}
					executionKind := kind
					if kind == "tool-apis" {
						executionKind = "tool_api"
					}
					q := integrationrun.Request{Kind: executionKind, ResourceID: r.PathValue("id"), Operation: operation}
					if operation == "validate" && kind == "mcp" {
						if _, err = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 2<<20)); err != nil {
							return fault.New(413, "request_too_large", "请求超过限制")
						}
						q.Input = json.RawMessage(`{}`)
					} else {
						raw, err := jsonio.Decode[json.RawMessage](w, r, 2<<20)
						if err != nil {
							return err
						}
						if operation == "call" {
							input, err := integrations.ParseCall(executionKind, raw)
							if err != nil {
								return err
							}
							q.RequestID, q.ExpectedRevision, q.Input, q.ToolName = input.RequestID, input.ExpectedRevision, input.Input, input.ToolName
						} else {
							q.Input, err = integrations.ParseValidationInput(executionKind, raw)
							if err != nil {
								return err
							}
						}
					}
					if operation == "validate" {
						id, err := uuid.NewRandom()
						if err != nil {
							return err
						}
						q.RequestID = id.String()
					}
					task, pending, err := t.IntegrationJobs.Start(r.Context(), authority, q)
					if err != nil {
						return err
					}
					if pending != nil {
						completed, err := pending.Wait(r.Context())
						if err != nil {
							return err
						}
						task = completed.Task
						if operation == "validate" {
							if err = authority.Authorize(r.Context()); err != nil {
								return err
							}
							jsonio.Write(w, 200, completed.Validation)
							return nil
						}
					}
					if err = authority.Authorize(r.Context()); err != nil {
						return err
					}
					jsonio.Write(w, 200, task)
					return nil
				}))
			}
		}
		mux.HandleFunc("POST "+prefix+"/validation-attempts/{id}/reconcile", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, authority, err := b.integrationExecution(r)
			if err != nil {
				return err
			}
			if err = t.IntegrationJobs.Reconcile(r.Context(), authority, r.PathValue("id")); err != nil {
				return err
			}
			task, err := t.IntegrationJobs.Task(r.Context(), authority, r.PathValue("id"))
			if err != nil {
				return err
			}
			status := "completed"
			if task.Outcome != nil && task.Outcome.Error != nil && task.Outcome.Error.Code == "integration_not_issued" {
				status = "not-started"
			}
			jsonio.Write(w, 200, protocol.ValidationReconcile{ID: task.ID, Status: status, Released: true})
			return nil
		}))
		mux.HandleFunc("GET "+prefix+"/tasks/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, authority, err := b.integrationExecution(r)
			if err != nil {
				return err
			}
			out, err := t.IntegrationJobs.Task(r.Context(), authority, r.PathValue("id"))
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
		mux.HandleFunc("GET "+prefix+"/tasks/{id}/events", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, authority, err := b.integrationExecution(r)
			if err != nil {
				return err
			}
			after := int64(0)
			if raw := r.URL.Query().Get("after"); raw != "" {
				after, err = strconv.ParseInt(raw, 10, 64)
				if err != nil || after < 0 {
					return fault.New(422, "validation", "事件位置无效")
				}
			}
			out, err := t.IntegrationJobs.Events(r.Context(), authority, r.PathValue("id"), after)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, map[string]any{"events": out})
			return nil
		}))
		mux.HandleFunc("POST "+prefix+"/tasks/{id}/cancel", handle(func(w http.ResponseWriter, r *http.Request) error {
			t, authority, err := b.integrationExecution(r)
			if err != nil {
				return err
			}
			out, err := t.IntegrationJobs.Cancel(r.Context(), authority, r.PathValue("id"))
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
