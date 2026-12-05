package speechinstall

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

func TestFailureRetainsOwnedBytesAndNeverInstalls(t *testing.T) {
	op, spec := commandFixture(t, "failed")
	if _, e := op.command(context.Background(), spec, scope()); e == nil {
		t.Fatal("synthetic failure absent")
	}
	before, e := os.ReadFile(filepath.Join(op.absolute(), "command-dependency_check.json"))
	if e != nil {
		t.Fatal(e)
	}
	if e = op.RetainFailure(context.Background(), nil, scope()); e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(filepath.Join(op.absolute(), "command-dependency_check.json"))
	if string(before) != string(after) {
		t.Fatal("failed original rewritten")
	}
	state, _, e := op.store.loadState()
	if e != nil || len(state.Failed) != 1 || len(state.Models) != 0 || len(state.History) != 0 {
		t.Fatal("failure became runtime state")
	}
	if e = op.store.CheckGate(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e = op.store.Verify(context.Background(), localspeech.QwenSmall, auth); e == nil {
		t.Fatal("retained failure became installed")
	}
	next, e := op.store.Begin(context.Background(), request(), scope())
	if e != nil {
		t.Fatal("fresh explicit operation remained blocked", e)
	}
	next.Close()
}
func TestFailureRestartNeedsDurableJoinedProof(t *testing.T) {
	op, spec := commandFixture(t, "failed")
	op.command(context.Background(), spec, scope())
	op.Close()
	s, e := Open(op.store.path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if s.ReconcileFailure(context.Background(), nil, scope()) == nil {
		t.Fatal("restart inferred process cleanup from absent live child")
	}
	if s.CheckGate(context.Background()) == nil {
		t.Fatal("unproved failure cleared gate")
	}
}
func TestFailureLostObservationReconcilesNoCommandReplay(t *testing.T) {
	op, spec := commandFixture(t, "failed")
	op.command(context.Background(), spec, scope())
	sc := scope()
	sc.Observe = func(o Observation) error {
		if o.Phase == "failed_retained" {
			return errors.New("lost")
		}
		return nil
	}
	if op.RetainFailure(context.Background(), nil, sc) == nil {
		t.Fatal("lost observation ignored")
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("lost observation cleared gate")
	}
	s, e := Open(op.store.path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.ReconcileFailure(context.Background(), nil, scope()); e != nil {
		t.Fatal(e)
	}
	if e = s.CheckGate(context.Background()); e != nil {
		t.Fatal(e)
	}
	state, _, _ := s.loadState()
	if state.Sequence != 1 || len(state.Failed) != 1 {
		t.Fatal("failure reconciliation duplicated record")
	}
}
func TestFailureUnknownOwnerAlwaysLookupAndRetainsGate(t *testing.T) {
	op, p, owner := readyPrepared(t)
	owner.unknown = true
	if _, e := p.Commit(context.Background(), owner, scope()); e == nil {
		t.Fatal("expected unknown owner")
	}
	if op.RetainFailure(context.Background(), owner, scope()) == nil || owner.lookups != 1 {
		t.Fatal("unknown owner bypassed lookup")
	}
	owner.receipt = OwnerReceipt{}
	if op.RetainFailure(context.Background(), owner, scope()) == nil || owner.lookups != 2 {
		t.Fatal("absent owner receipt treated as commit fence")
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("unknown owner released")
	}
	if _, e := os.Stat(filepath.Join(op.absolute(), "failure.json")); !os.IsNotExist(e) {
		t.Fatal("owner-issued operation retained as failure")
	}
}
func TestFailureBadOrExtraFactsRemainBlocked(t *testing.T) {
	for _, mode := range []string{"cleanup", "extra"} {
		t.Run(mode, func(t *testing.T) {
			op, spec := commandFixture(t, "failed")
			op.command(context.Background(), spec, scope())
			if mode == "extra" {
				os.WriteFile(filepath.Join(op.absolute(), "unknown-original"), []byte("keep"), 0600)
			} else {
				raw, _ := read(op.dir, "command-dependency_check.json")
				var p commandProof
				json.Unmarshal(raw, &p)
				p.CleanupUnconfirmed = true
				raw, _ = json.Marshal(p)
				os.WriteFile(filepath.Join(op.absolute(), "command-dependency_check.json"), raw, 0600)
			}
			if op.RetainFailure(context.Background(), nil, scope()) == nil {
				t.Fatal("unknown facts accepted")
			}
			if op.store.CheckGate(context.Background()) == nil {
				t.Fatal("unknown failure released")
			}
			if mode == "extra" {
				if raw, _ := os.ReadFile(filepath.Join(op.absolute(), "unknown-original")); string(raw) != "keep" {
					t.Fatal("unknown original deleted")
				}
			}
		})
	}
}

type blockedArtifacts struct{ started chan struct{} }

func (b blockedArtifacts) Open(ctx context.Context, _ localspeech.Artifact) (*os.File, error) {
	close(b.started)
	<-ctx.Done()
	return nil, ctx.Err()
}
func TestFailureCancelsAndJoinsWholePreparation(t *testing.T) {
	op, options, _ := prepareFixture(t, localspeech.QwenSmall)
	source := blockedArtifacts{make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, e := op.Prepare(context.Background(), options, source, scope()); done <- e }()
	select {
	case <-source.started:
	case <-time.After(5 * time.Second):
		t.Fatal("prepare did not reach source")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := op.RetainFailure(ctx, nil, scope()); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("prepare continued after close")
		}
	default:
		t.Fatal("retained before full preparation joined")
	}
	if e := op.store.CheckGate(ctx); e != nil {
		t.Fatal(e)
	}
}
