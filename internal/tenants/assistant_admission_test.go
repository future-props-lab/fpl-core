package tenants

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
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

func TestApprovedActionClaimSharesStopGate(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprintf("stop-first-%t", before), func(t *testing.T) {
			ctx := context.Background()
			m, a := integrationManager(t)
			tenant, err := m.Open(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			records, _ := tenant.Assistant.Records(a.ID, a.ID)
			c, _ := records.Create(ctx)
			raw, err := records.Propose(ctx, c.ID, json.RawMessage(`{"tool_name":"write_work_file","arguments":{"name":"out.txt","content":"approved"}}`))
			if err != nil {
				t.Fatal(err)
			}
			var action struct {
				ID   string `json:"id"`
				Hash string `json:"arguments_sha256"`
			}
			json.Unmarshal(raw, &action)
			decision, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.Hash})
			if _, err = records.Decide(ctx, c.ID, action.ID, decision); err != nil {
				t.Fatal(err)
			}
			if before {
				if err = m.PrepareStop(ctx); err != nil {
					t.Fatal(err)
				}
				called := false
				if _, _, err = m.ClaimAssistantAction(ctx, a.ID, c.ID, action.ID, func(context.Context) error { called = true; return nil }, assistant.WorkFileAction); err == nil || called {
					t.Fatal("confirmed stop admitted effect", called, err)
				}
				return
			}
			var first sync.Once
			entered, release := make(chan struct{}), make(chan struct{})
			type result struct {
				owned assistant.OwnedAction
				err   error
			}
			claimed := make(chan result, 1)
			go func() {
				owned, _, err := m.ClaimAssistantAction(ctx, a.ID, c.ID, action.ID, func(context.Context) error { first.Do(func() { close(entered); <-release }); return nil }, assistant.WorkFileAction)
				claimed <- result{owned, err}
			}()
			<-entered
			stopped := make(chan error, 1)
			go func() { stopped <- m.PrepareStop(ctx) }()
			close(release)
			claim := <-claimed
			if claim.err != nil {
				t.Fatal(claim.err)
			}
			if err = <-stopped; err == nil || m.Stopping() {
				t.Fatal("stop missed claimed effect", err)
			}
			data, err := claim.owned.ExecuteWorkFile(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = claim.owned.Finish(ctx, "completed", data); err != nil {
				t.Fatal(err)
			}
			if err = m.PrepareStop(ctx); err != nil {
				t.Fatal("settled action blocked stop", err)
			}
		})
	}
}
