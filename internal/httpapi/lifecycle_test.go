package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestProviderLifecycleFencesOnlyOwnTasksAndRetainsUnknownResult(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:33336", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	create := func(application, request string) taskstore.Task {
		t.Helper()
		task, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: application, SessionID: "synthetic", RequestID: request}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	queued := create(app.ID, "queued")
	running := create(app.ID, "running")
	foreign := create("other-app", "foreign")
	if _, err := tenant.Store.Transition(ctx, running.ID, "queued", func(task *taskstore.Task) error { task.Status = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	call := func(action, operation string, browser bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/lifecycle", strings.NewReader(`{"action":"`+action+`","operation":"`+operation+`"}`))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		if browser {
			r.Header.Set("Origin", b.Identity.Origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("stop", "one", true); w.Code != 403 {
		t.Fatal("browser controlled provider lifecycle", w.Code)
	}
	w := call("stop", "one", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), running.ID) || strings.Contains(w.Body.String(), foreign.ID) || strings.Contains(w.Body.String(), queued.ID) {
		t.Fatal("stop receipt lost task boundary or unknown result", w.Code, w.Body.String())
	}
	if task, err := tenant.Store.Task(ctx, foreign.ID); err != nil || task.Status != "queued" {
		t.Fatal("other application's task changed", err)
	}
	if task, err := tenant.Store.Task(ctx, queued.ID); err != nil || task.Status != "cancelled" {
		t.Fatal("native unissued queue not cancelled", err)
	}
	if _, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: app.ID, SessionID: "synthetic", RequestID: "blocked"}, nil); err == nil {
		t.Fatal("admission escaped fence")
	}
	if w := call("resume", "other-operation", false); w.Code != 409 {
		t.Fatal("foreign operation resumed fence", w.Code)
	}
	if w := call("resume", "one", false); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: app.ID, SessionID: "synthetic", RequestID: "resumed"}, nil); err != nil {
		t.Fatal(err)
	}
}
