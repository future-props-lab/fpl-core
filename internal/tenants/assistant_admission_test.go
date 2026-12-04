package tenants

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"
)

func TestAssistantAdmissionCannotRacePastConfirmedStop(t *testing.T) {
	ctx := context.Background()
	m, a := integrationManager(t)
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	r, err := tenant.Assistant.Records(a.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareStop(ctx); err != nil {
		t.Fatal(err)
	}
	called := false
	_, _, err = m.AdmitAssistant(ctx, a.ID, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), func(context.Context) error { called = true; return nil })
	if err == nil || called {
		t.Fatal("confirmed stop admitted new execution", called, err)
	}
	active, err := r.Active(ctx)
	if err != nil || active != nil {
		t.Fatal("fenced admission wrote active run", active, err)
	}
}

func TestStopObservesAssistantAdmittedWhileItsGateWasHeld(t *testing.T) {
	ctx := context.Background()
	m, a := integrationManager(t)
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	r, err := tenant.Assistant.Records(a.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	type admission struct {
		owned assistant.OwnedRun
		err   error
	}
	admitted := make(chan admission, 1)
	go func() {
		o, _, err := m.AdmitAssistant(ctx, a.ID, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), func(context.Context) error { close(entered); <-release; return nil })
		admitted <- admission{o, err}
	}()
	<-entered
	stopped := make(chan error, 1)
	go func() { stopped <- m.PrepareStop(ctx) }()
	close(release)
	result := <-admitted
	if result.err != nil {
		t.Fatal(result.err)
	}
	if err = <-stopped; err == nil || m.Stopping() {
		t.Fatal("stop missed admitted run or left admission fenced", err)
	}
	if _, err = result.owned.Finish(ctx, "completed", nil); err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareStop(ctx); err != nil {
		t.Fatal("settled run still blocked stop", err)
	}
}
