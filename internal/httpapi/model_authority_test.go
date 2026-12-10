package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type authorityProbeDriver struct {
	started, release chan struct{}
	ioCalls          atomic.Int32
}

func (*authorityProbeDriver) Validate(protocol.Execution, catalog.Connection) error { return nil }
func (*authorityProbeDriver) Execute(context.Context, protocol.Execution, catalog.Connection, execution.Emit) (json.RawMessage, error) {
	return nil, fmt.Errorf("observer was bypassed")
}
func (d *authorityProbeDriver) ExecuteObserved(ctx context.Context, _ protocol.Execution, _ catalog.Connection, _ execution.Emit, _ func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok {
		return nil, fmt.Errorf("missing original authority")
	}
	close(d.started)
	select {
	case <-d.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := authority.Check(ctx); err != nil {
		return nil, &execution.OutcomeError{Code: "session_revoked_before_io", Message: "no model request was sent"}
	}
	d.ioCalls.Add(1)
	return json.RawMessage(`{"synthetic":true}`), nil
}

func TestModelHTTPPreservesOriginalSessionKindAndRevocationBeforeIO(t *testing.T) {
	for _, mode := range []string{"core-rest", "core-rpc", "app-browser", "app-plugin"} {
		t.Run(mode, func(t *testing.T) {
			b, handler, owner := businessFixture(t)
			ctx := context.Background()
			session := owner
			audience := "core"
			appToken := ""
			if strings.HasPrefix(mode, "app-") {
				app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
				if err != nil {
					t.Fatal(err)
				}
				if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
					t.Fatal(err)
				}
				session, err = b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "app-plugin" {
					session, err = b.Identity.Store.DelegateApplication(ctx, app.ID, session.Token)
					if err != nil {
						t.Fatal(err)
					}
				}
				audience = app.ID
				appToken = app.Token
			}
			tenant, err := b.Tenants.Open(ctx, owner.Account)
			if err != nil {
				t.Fatal(err)
			}
			_, err = tenant.Catalog.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "authority-probe", Name: "Synthetic", Kind: "openai", BaseURL: "https://example.invalid/v1", Enabled: true, Models: []catalog.Model{{ID: "probe-model", Slug: "probe", Enabled: true, Capabilities: []string{"chat"}}}}}, Defaults: map[string]string{"chat": "probe-model"}}, 0, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			probe := &authorityProbeDriver{started: make(chan struct{}), release: make(chan struct{})}
			tenant.Execution.Driver = probe
			input := `{"request_id":"session-bound-model","capability":"chat","prompt":"synthetic"}`
			var response *httptest.ResponseRecorder
			if mode == "core-rest" {
				response = request(t, handler, "POST", "/v1/tasks", input, &session, b.Identity.Origin)
			} else if mode == "core-rpc" {
				response = request(t, handler, "POST", "/v1/rpc", `{"method":"task.submit","params":`+input+`}`, &session, b.Identity.Origin)
			} else {
				r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+audience+"/rpc", strings.NewReader(`{"session":"`+session.Token+`","method":"task.submit","params":`+input+`}`))
				r.Header.Set("Authorization", "Bearer "+appToken)
				r.Header.Set("Content-Type", "application/json")
				response = httptest.NewRecorder()
				handler.ServeHTTP(response, r)
			}
			if response.Code != 200 {
				t.Fatal("model admission", response.Code, response.Body.String())
			}
			var public protocol.Task
			if err = json.Unmarshal(response.Body.Bytes(), &public); err != nil {
				t.Fatal(err)
			}
			select {
			case <-probe.started:
			case <-time.After(5 * time.Second):
				t.Fatal("owned model did not start")
			}
			private, err := tenant.Store.Task(ctx, public.ID)
			if err != nil {
				t.Fatal(err)
			}
			verified, err := b.Identity.Store.Session(ctx, session.Token, audience)
			if err != nil {
				t.Fatal(err)
			}
			if appToken != "" {
				body, _ := json.Marshal(map[string]string{"application_id": audience, "session": session.Token})
				r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/identity/introspect", strings.NewReader(string(body)))
				r.Header.Set("Authorization", "Bearer "+appToken)
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				var publicSession struct{ Kind, Audience string }
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &publicSession) != nil || publicSession.Kind != verified.Kind || publicSession.Audience != audience {
					t.Fatal("session provenance metadata", w.Code, w.Body.String())
				}
				// The pre-existing public session_id is an opaque identifier,
				// never the bearer/CSRF used to exercise the session.
				if strings.Contains(w.Body.String(), session.Token) || strings.Contains(w.Body.String(), session.CSRF) && session.CSRF != "" {
					t.Fatal("session bearer or CSRF escaped")
				}
			}
			expected, err := identity.ModelTaskCredential(verified)
			if err != nil || private.CredentialID != expected {
				t.Fatal("original audience/kind/digest not bound", err)
			}
			for _, secret := range []string{session.Token, session.CSRF, verified.Digest, expected} {
				if strings.Contains(response.Body.String(), secret) {
					t.Fatal("private session material escaped")
				}
			}
			if err = b.Identity.Store.Revoke(ctx, session.Token); err != nil {
				t.Fatal(err)
			}
			close(probe.release)
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				private, err = tenant.Store.Task(ctx, public.ID)
				if err != nil {
					t.Fatal(err)
				}
				if private.Outcome != nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if probe.ioCalls.Load() != 0 || private.Outcome == nil || private.Outcome.Status != "failed" {
				t.Fatal("revoked original session performed model I/O")
			}
		})
	}
}
