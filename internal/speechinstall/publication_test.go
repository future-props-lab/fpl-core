package speechinstall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
)

type testOwner struct {
	calls, lookups int
	receipt        OwnerReceipt
	unknown        bool
	bad            bool
	publication    Publication
	onCommit       func()
}

func (o *testOwner) Commit(_ context.Context, p Publication) (OwnerReceipt, error) {
	o.calls++
	o.publication = p
	o.receipt = OwnerReceipt{1, p.OperationID, p.RequestSHA256, p.PreparedSHA256, p.Request.ExpectedConfigRevision + 1, "synthetic-owner-receipt"}
	if o.bad {
		o.receipt.PreparedSHA256 = sha([]byte("other"))
	}
	if o.onCommit != nil {
		o.onCommit()
	}
	if o.unknown {
		return OwnerReceipt{}, errors.New("lost commit ack")
	}
	return o.receipt, nil
}
func (o *testOwner) Lookup(_ context.Context, p Publication) (OwnerReceipt, bool, error) {
	o.lookups++
	if p != o.publication {
		return OwnerReceipt{}, false, nil
	}
	return o.receipt, o.receipt.OperationID != "", nil
}
func readyPrepared(t *testing.T) (*Operation, *Prepared, *testOwner) {
	t.Helper()
	op, options, source := prepareFixture(t, localspeech.QwenSmall)
	p, e := op.Prepare(context.Background(), options, source, scope())
	if e != nil {
		t.Fatal(e)
	}
	return op, p, &testOwner{}
}
func auth(context.Context) error { return nil }
func TestOwnerPublicationAndReadOnlyVerify(t *testing.T) {
	op, p, owner := readyPrepared(t)
	receipt, e := p.Commit(context.Background(), owner, scope())
	if e != nil || receipt.ConfigRevision != 4 || owner.calls != 1 {
		t.Fatal("publication failed", e)
	}
	if e = op.store.CheckGate(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e = p.Proof(context.Background(), scope()); e == nil {
		t.Fatal("published staging capability still live")
	}
	installation, e := op.store.Verify(context.Background(), localspeech.QwenSmall, auth)
	if e != nil {
		t.Fatal(e)
	}
	defer installation.Close()
	config, e := installation.RuntimeConfig(context.Background(), auth)
	if e != nil || config.ModelID != localspeech.QwenSmall || config.ModelRoot != filepath.Join(op.absolute(), "weights") {
		t.Fatal("invalid private runtime config", e)
	}
	contract := op.contract
	spec := localspeech.EnvironmentSpec{EnvironmentRoot: config.EnvironmentRoot, InterpreterRoot: config.InterpreterRoot, Executable: config.Executable, ExecutableSHA256: config.ExecutableSHA256, Family: contract.Definition.EnvironmentFamily, EnvironmentVersion: contract.Definition.EnvironmentVersion, RequirementsSHA256: contract.RequirementsSHA256, PythonArchive: contract.PythonArchive, UVArchive: contract.UVArchive, OfficialSource: contract.OfficialSource}
	if e = config.VerifyEnvironment(context.Background(), spec); e != nil {
		t.Fatal(e)
	}
	spec.ExecutableSHA256 = sha([]byte("other"))
	if config.VerifyEnvironment(context.Background(), spec) == nil {
		t.Fatal("unbound environment accepted")
	}
	traceBefore, _ := os.ReadFile(filepath.Join(op.absolute(), "maintenance-home", "actual-command-trace"))
	for j := 0; j < 3; j++ {
		if e = installation.Check(context.Background(), auth); e != nil {
			t.Fatal(e)
		}
	}
	traceAfter, _ := os.ReadFile(filepath.Join(op.absolute(), "maintenance-home", "actual-command-trace"))
	if string(traceBefore) != string(traceAfter) || len(strings.Fields(string(traceAfter))) != 4 {
		t.Fatal("Verify silently reloaded model")
	}
	os.WriteFile(filepath.Join(op.absolute(), "environment", "unknown.py"), []byte("unknown"), 0600)
	if installation.Check(context.Background(), auth) == nil {
		t.Fatal("unknown executable ignored")
	}
	if _, e = op.store.Verify(context.Background(), localspeech.QwenSmall, auth); e == nil {
		t.Fatal("changed environment adopted on reopen")
	}
}
func TestUnknownOwnerCommitRestartLookupOnly(t *testing.T) {
	op, p, owner := readyPrepared(t)
	owner.unknown = true
	if _, e := p.Commit(context.Background(), owner, scope()); e == nil {
		t.Fatal("lost ack cleared gate")
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("unknown no gate")
	}
	op.Close()
	s, e := Open(op.store.path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.contractFor = op.store.contractFor
	s.engineFiles = op.store.engineFiles
	if _, e = s.Verify(context.Background(), localspeech.QwenSmall, auth); e == nil {
		t.Fatal("pending adopted")
	}
	before, _ := os.ReadFile(filepath.Join(op.absolute(), "maintenance-home", "actual-command-trace"))
	receipt, e := s.Reconcile(context.Background(), owner, scope())
	if e != nil || receipt.ConfigRevision != 4 || owner.calls != 1 || owner.lookups != 1 {
		t.Fatal("reconcile failed/replayed", e)
	}
	after, _ := os.ReadFile(filepath.Join(op.absolute(), "maintenance-home", "actual-command-trace"))
	if string(before) != string(after) {
		t.Fatal("reconcile reran tools")
	}
	i, e := s.Verify(context.Background(), localspeech.QwenSmall, auth)
	if e != nil {
		t.Fatal(e)
	}
	i.Close()
}
func TestOwnerStateWriteThenLostPublishedObservationReconciles(t *testing.T) {
	op, p, owner := readyPrepared(t)
	sc := scope()
	sc.Observe = func(o Observation) error {
		if o.Phase == "published" {
			return errors.New("lost")
		}
		return nil
	}
	if _, e := p.Commit(context.Background(), owner, sc); e == nil {
		t.Fatal("lost ack accepted")
	}
	state, _, e := op.store.loadState()
	if e != nil || state.Sequence != 1 {
		t.Fatal("confirmed state not retained")
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("lost observation removed gate")
	}
	if _, e = op.store.Reconcile(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	state, _, e = op.store.loadState()
	if e != nil || state.Sequence != 1 || owner.calls != 1 {
		t.Fatal("duplicated state/owner commit")
	}
}
func TestBadOwnerReceiptAndUnconfirmedCommandFailClosed(t *testing.T) {
	for _, mode := range []string{"owner", "command", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			op, p, owner := readyPrepared(t)
			if mode == "owner" {
				owner.bad = true
			}
			if mode == "command" {
				os.WriteFile(filepath.Join(op.absolute(), "command-model_check.json"), []byte("{}"), 0600)
			}
			if mode == "bytes" {
				os.WriteFile(filepath.Join(op.absolute(), "weights", "model.safetensors"), []byte("corrupt"), 0600)
			}
			if _, e := p.Commit(context.Background(), owner, scope()); e == nil {
				t.Fatal("invalid proof published")
			}
			if mode != "owner" && owner.calls != 0 {
				t.Fatal("called owner without complete preparation")
			}
			if op.store.CheckGate(context.Background()) == nil {
				t.Fatal("invalid proof released gate")
			}
		})
	}
}
func TestMissingMarkerAndCopiedReadyNeverInstalled(t *testing.T) {
	s := store(t)
	os.WriteFile(filepath.Join(s.path, "ready"), []byte("1\n"), 0600)
	if _, e := s.Verify(context.Background(), localspeech.QwenSmall, auth); e == nil {
		t.Fatal("adopted unknown marker")
	}
}

func TestMissingRegisteredGenerationBlocksFurtherAdmission(t *testing.T) {
	op, p, owner := readyPrepared(t)
	if _, e := p.Commit(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	if e := op.Close(); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(op.absolute(), filepath.Join(privateRoot(t), "preserved-original")); e != nil {
		t.Fatal(e)
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("missing registered generation adopted as clean root")
	}
	if _, e := op.store.Begin(context.Background(), request(), scope()); e == nil {
		t.Fatal("started mutation over lost registered original")
	}
}
