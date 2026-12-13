package stopcheck

import (
	"context"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type ports struct {
	steps                string
	refsErr, dispatchErr error
}

func (p *ports) ResumePending(context.Context) error {
	p.steps += "refs"
	return p.refsErr
}
func (p *ports) LifecycleBlockers(context.Context) ([]protocol.LifecycleBlocker, error) {
	p.steps += "/dispatch"
	return []protocol.LifecycleBlocker{{Kind: "remote", ID: "one"}}, p.dispatchErr
}

func TestDispatchChecksRequireBothPortsAndAllLedgers(t *testing.T) {
	ctx := t.Context()
	p := &ports{}
	if _, err := WithDispatch(ctx, p, nil, nil); err == nil || p.steps != "" {
		t.Fatal("missing dispatch must prevent settlement")
	}
	if _, err := WithReferences(ctx, nil, nil); err == nil {
		t.Fatal("missing references accepted")
	}
	unconfirmed := errors.New("unconfirmed")
	checks := []Ledger{{DB: ledgerDB(t), Table: "tasks", Column: "state", Terminal: []string{"done"}}}
	if got, err := WithReferences(ctx, &ports{refsErr: unconfirmed}, checks); err != unconfirmed || got != nil {
		t.Fatal(got, err)
	}
	p.refsErr = unconfirmed
	if got, err := WithDispatch(ctx, p, p, checks); err != unconfirmed || got != nil || p.steps != "refs" {
		t.Fatal(got, err, p.steps)
	}
	p = &ports{dispatchErr: unconfirmed}
	if got, err := WithDispatch(ctx, p, p, checks); err != unconfirmed || got != nil || p.steps != "refs/dispatch" {
		t.Fatal(got, err, p.steps)
	}
	p = &ports{}
	if got, err := WithDispatch(ctx, p, p, checks); err == nil || got != nil || p.steps != "refs/dispatch" {
		t.Fatal("partial results on missing ledger", got, err, p.steps)
	}
	if _, err := checks[0].DB.ExecContext(ctx, "CREATE TABLE tasks(state TEXT); INSERT INTO tasks VALUES('waiting'),('done')"); err != nil {
		t.Fatal(err)
	}
	p = &ports{}
	got, err := WithDispatch(ctx, p, p, checks)
	if err != nil || p.steps != "refs/dispatch" || len(got) != 2 || got[0].ID != "one" || got[1].Kind != "tasks" || got[1].Error != "waiting" {
		t.Fatal(got, err, p.steps)
	}
}
