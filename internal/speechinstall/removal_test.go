package speechinstall

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/google/uuid"
)

func beginMaintenance(t *testing.T, s *Store, model, action string, revision int64) *Operation {
	t.Helper()
	r := request()
	r.ModelID = model
	r.Action = action
	r.ExpectedConfigRevision = revision
	c, e := s.contractFor(model, action)
	if e != nil {
		t.Fatal(e)
	}
	op, e := s.begin(context.Background(), r, scope(), c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { op.Close() })
	return op
}
func removalFixture(t *testing.T) (*Operation, *Removal, *Operation) {
	t.Helper()
	installed, p, owner := readyPrepared(t)
	if _, e := p.Commit(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	verified, e := installed.store.Verify(context.Background(), localspeech.QwenSmall, auth)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { verified.Close() })
	op := beginMaintenance(t, installed.store, localspeech.QwenSmall, "uninstall", 4)
	removal, e := op.PrepareUninstall(context.Background(), verified, scope())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { removal.Close() })
	return op, removal, installed
}
func assertWeights(t *testing.T, op *Operation, present bool) {
	t.Helper()
	for _, weight := range op.contract.Definition.Weights {
		_, e := os.Lstat(filepath.Join(op.absolute(), "weights", weight.Path))
		if present && e != nil || !present && !os.IsNotExist(e) {
			t.Fatal("unexpected weights presence")
		}
	}
}
func TestUninstallOnlyAfterOwnerReceiptAndExactRemainingInventory(t *testing.T) {
	op, removal, installed := removalFixture(t)
	assertWeights(t, installed, true)
	proof, e := removal.Proof(context.Background(), scope())
	if e != nil || proof.Files != 2 || proof.Generations != 1 {
		t.Fatal("incomplete deletion plan", e)
	}
	owner := &testOwner{onCommit: func() { assertWeights(t, installed, true) }}
	if _, e = removal.Commit(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	assertWeights(t, installed, false)
	for _, name := range []string{"environment/installed-module.py", "extracted-python/python/bin/python3", "artifact-" + sha([]byte("weight:model.safetensors"))} {
		if _, e = os.Stat(filepath.Join(installed.absolute(), name)); e != nil {
			t.Fatal("removed shared environment/cache", e)
		}
	}
	if e = op.store.CheckGate(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e = op.store.Verify(context.Background(), localspeech.QwenSmall, auth); e == nil {
		t.Fatal("uninstalled model still installed")
	}
	state, _, _ := op.store.loadState()
	g, e := op.store.verifyGeneration(context.Background(), installed.record.OperationID, state.History[installed.record.OperationID], scope())
	if e != nil {
		t.Fatal("retained environment lost full deletion proof", e)
	}
	defer g.Close()
	os.WriteFile(filepath.Join(installed.absolute(), "weights", "model.safetensors"), []byte("synthetic fixed weights"), 0600)
	if g.check(context.Background(), scope()) == nil {
		t.Fatal("deletion proof ignored resurrected file")
	}
	if _, e = op.store.verifyGeneration(context.Background(), installed.record.OperationID, state.History[installed.record.OperationID], scope()); e == nil {
		t.Fatal("reopen ignored tombstone contents")
	}
}
func TestUninstallSharedQwenEnvironmentRemainsVerified(t *testing.T) {
	small, options, source := prepareFixture(t, localspeech.QwenSmall)
	p, e := small.Prepare(context.Background(), options, source, scope())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = p.Commit(context.Background(), &testOwner{}, scope()); e != nil {
		t.Fatal(e)
	}
	large := beginMaintenance(t, small.store, localspeech.QwenLarge, "install", 4)
	p, e = large.Prepare(context.Background(), options, source, scope())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = p.Commit(context.Background(), &testOwner{}, scope()); e != nil {
		t.Fatal(e)
	}
	verified, e := small.store.Verify(context.Background(), localspeech.QwenLarge, auth)
	if e != nil {
		t.Fatal(e)
	}
	defer verified.Close()
	remove := beginMaintenance(t, small.store, localspeech.QwenLarge, "uninstall", 5)
	plan, e := remove.PrepareUninstall(context.Background(), verified, scope())
	if e != nil {
		t.Fatal(e)
	}
	defer plan.Close()
	if _, e = plan.Commit(context.Background(), &testOwner{}, scope()); e != nil {
		t.Fatal(e)
	}
	assertWeights(t, large, false)
	assertWeights(t, small, true)
	remaining, e := small.store.Verify(context.Background(), localspeech.QwenSmall, auth)
	if e != nil {
		t.Fatal("shared environment lost", e)
	}
	defer remaining.Close()
	config, e := remaining.RuntimeConfig(context.Background(), auth)
	if e != nil || config.ModelRoot != filepath.Join(small.absolute(), "weights") || config.EnvironmentRoot != filepath.Join(large.absolute(), "environment") {
		t.Fatal("wrong surviving roots", e)
	}
}
func TestUninstallPartialLateObserverRestartsWithoutReplay(t *testing.T) {
	op, removal, installed := removalFixture(t)
	owner := &testOwner{}
	var count atomic.Int32
	sc := scope()
	sc.Observe = func(o Observation) error {
		if o.Phase == "weight_deleted" && count.Add(1) == 1 {
			return errors.New("lost")
		}
		return nil
	}
	if _, e := removal.Commit(context.Background(), owner, sc); e == nil {
		t.Fatal("partial deletion reported complete")
	}
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("partial no gate")
	}
	if _, e := os.Stat(filepath.Join(installed.absolute(), "weights", "config.json")); !os.IsNotExist(e) {
		t.Fatal("actual first deletion not retained")
	}
	if _, e := os.Stat(filepath.Join(installed.absolute(), "weights", "model.safetensors")); e != nil {
		t.Fatal("continued after late failure")
	}
	trace, _ := os.ReadFile(filepath.Join(installed.absolute(), "maintenance-home", "actual-command-trace"))
	removal.Close()
	op.Close()
	s, e := Open(op.store.path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.contractFor = op.store.contractFor
	s.engineFiles = op.store.engineFiles
	if _, e = s.Reconcile(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	assertWeights(t, installed, false)
	after, _ := os.ReadFile(filepath.Join(installed.absolute(), "maintenance-home", "actual-command-trace"))
	if string(after) != string(trace) || owner.calls != 1 || owner.lookups != 1 {
		t.Fatal("uninstall recovery replayed tool/owner")
	}
}
func TestUninstallUnknownOwnerCannotDeleteBeforeLookup(t *testing.T) {
	op, removal, installed := removalFixture(t)
	owner := &testOwner{unknown: true}
	if _, e := removal.Commit(context.Background(), owner, scope()); e == nil {
		t.Fatal("unknown owner accepted")
	}
	assertWeights(t, installed, true)
	if _, e := op.store.ReconcileUninstall(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	assertWeights(t, installed, false)
	if owner.calls != 1 || owner.lookups != 1 {
		t.Fatal("owner commit replayed")
	}
}
func TestUninstallExtraOrChangedOriginalBlocksAndKeepsAll(t *testing.T) {
	for _, mode := range []string{"extra", "changed", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			op, removal, installed := removalFixture(t)
			owner := &testOwner{onCommit: func() {
				if mode == "extra" {
					os.WriteFile(filepath.Join(installed.absolute(), "weights", "unknown"), []byte("keep"), 0600)
				} else if mode == "replaced" {
					replacement := filepath.Join(installed.absolute(), "maintenance-tmp", "replacement")
					os.WriteFile(replacement, []byte("synthetic fixed weights"), 0600)
					os.Rename(replacement, filepath.Join(installed.absolute(), "weights", "model.safetensors"))
				} else {
					os.WriteFile(filepath.Join(installed.absolute(), "weights", "model.safetensors"), []byte("synthetic fixed weights"), 0600)
				}
			}}
			if _, e := removal.Commit(context.Background(), owner, scope()); e == nil {
				t.Fatal("changed input accepted")
			}
			assertWeights(t, installed, true)
			if _, e := op.store.ReconcileUninstall(context.Background(), owner, scope()); e == nil {
				t.Fatal("changed input re-adopted")
			}
			assertWeights(t, installed, true)
			if op.store.CheckGate(context.Background()) == nil {
				t.Fatal("changed input cleared gate")
			}
			if mode == "extra" {
				if raw, _ := os.ReadFile(filepath.Join(installed.absolute(), "weights", "unknown")); string(raw) != "keep" {
					t.Fatal("unknown removed")
				}
			}
		})
	}
}
func TestUninstallIssuedMissingAfterActualDeleteIsReconciled(t *testing.T) {
	op, removal, installed := removalFixture(t)
	owner := &testOwner{unknown: true}
	removal.Commit(context.Background(), owner, scope())
	if e := saveOwnerReceipt(op, owner.receipt); e != nil {
		t.Fatal(e)
	}
	target := removal.plan.Targets[0]
	file := target.Files[0]
	progress := removalProgress{1, op.record.OperationID, sha(removal.raw), map[string]string{removalKey(target.GenerationID, file.Path): "issued"}}
	raw, _ := json.Marshal(progress)
	if e := exclusive(op.root, "deletion-progress.json", raw); e != nil {
		t.Fatal(e)
	}
	if e := removeKnownWeight(context.Background(), removal.targets[target.GenerationID], target, file, scope()); e != nil {
		t.Fatal(e)
	}
	removal.Close()
	op.Close()
	s, e := Open(op.store.path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.contractFor = op.store.contractFor
	s.engineFiles = op.store.engineFiles
	if _, e = s.ReconcileUninstall(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	assertWeights(t, installed, false)
}
func TestRemovalPlanRejectsArbitraryPathsAndUnknownProgress(t *testing.T) {
	op, removal, _ := removalFixture(t)
	plan := removal.plan
	plan.Targets = append([]removalTarget(nil), plan.Targets...)
	plan.Targets[0].Files = append([]installedFile(nil), plan.Targets[0].Files...)
	plan.Targets[0].Files[0].Path = "environment/bin/python"
	if validateRemovalPlan(op, plan) == nil {
		t.Fatal("nonweight path accepted")
	}
	progress := removalProgress{1, op.record.OperationID, sha(removal.raw), map[string]string{uuid.NewString() + ":weights/unknown": "deleted"}}
	if validateRemovalProgress(op, removal.plan, removal.raw, progress, false) == nil {
		t.Fatal("unknown progress accepted")
	}
	if strings.Contains(string(removal.raw), "file://") {
		t.Fatal("unexpected external path")
	}
}

func TestUninstallCompletedDeletionLostPublicationObservation(t *testing.T) {
	op, removal, installed := removalFixture(t)
	owner := &testOwner{}
	sc := scope()
	sc.Observe = func(o Observation) error {
		if o.Phase == "uninstalled" {
			return errors.New("lost")
		}
		return nil
	}
	if _, e := removal.Commit(context.Background(), owner, sc); e == nil {
		t.Fatal("lost final observation ignored")
	}
	assertWeights(t, installed, false)
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("unknown final gate cleared")
	}
	state, _, e := op.store.loadState()
	if e != nil || state.Sequence != 2 {
		t.Fatal("confirmed removal state missing")
	}
	if _, e = op.store.ReconcileUninstall(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	state, _, e = op.store.loadState()
	if e != nil || state.Sequence != 2 || owner.calls != 1 {
		t.Fatal("repeated removal publication")
	}
}
func TestUninstallPartialUnknownFileNeverDeleted(t *testing.T) {
	op, removal, installed := removalFixture(t)
	owner := &testOwner{}
	sc := scope()
	sc.Observe = func(o Observation) error {
		if o.Phase == "weight_deleted" {
			return os.WriteFile(filepath.Join(installed.absolute(), "weights", "foreign-original"), []byte("keep"), 0600)
		}
		return nil
	}
	if _, e := removal.Commit(context.Background(), owner, sc); e == nil {
		t.Fatal("unknown file after partial delete ignored")
	}
	if _, e := op.store.ReconcileUninstall(context.Background(), owner, scope()); e == nil {
		t.Fatal("unknown file adopted by reconcile")
	}
	if raw, _ := os.ReadFile(filepath.Join(installed.absolute(), "weights", "foreign-original")); string(raw) != "keep" {
		t.Fatal("unknown original deleted")
	}
	if _, e := os.Stat(filepath.Join(installed.absolute(), "weights", "model.safetensors")); e != nil {
		t.Fatal("continued deleting remaining known originals")
	}
}
func TestRemovalBusyProofDoesNotReadMutatingTree(t *testing.T) {
	_, removal, _ := removalFixture(t)
	entered := make(chan struct{})
	resume := make(chan struct{})
	owner := &testOwner{onCommit: func() { close(entered); <-resume }}
	done := make(chan error, 1)
	go func() { _, e := removal.Commit(context.Background(), owner, scope()); done <- e }()
	<-entered
	for j := 0; j < 8; j++ {
		if _, e := removal.Proof(context.Background(), scope()); e == nil {
			t.Fatal("mutable removal proof accepted concurrently")
		}
	}
	close(resume)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestUninstallLateAuthorityAfterQuarantineRestoresAndReconciles(t *testing.T) {
	op, removal, installed := removalFixture(t)
	owner := &testOwner{}
	first := filepath.Join(installed.absolute(), "weights", "config.json")
	before, _ := os.Stat(first)
	var revoked atomic.Bool
	sc := scope()
	sc.Check = func(context.Context) error {
		if _, e := os.Lstat(first); os.IsNotExist(e) {
			revoked.Store(true)
		}
		if revoked.Load() {
			return errors.New("revoked")
		}
		return nil
	}
	if _, e := removal.Commit(context.Background(), owner, sc); e == nil || !revoked.Load() {
		t.Fatal("late revoke not exercised")
	}
	after, e := os.Stat(first)
	if e != nil || !os.SameFile(before, after) {
		t.Fatal("Kit did not restore original inode")
	}
	assertWeights(t, installed, true)
	if op.store.CheckGate(context.Background()) == nil {
		t.Fatal("late revoke cleared gate")
	}
	if _, e = op.store.ReconcileUninstall(context.Background(), owner, scope()); e != nil {
		t.Fatal("known restored original unrecoverable", e)
	}
	assertWeights(t, installed, false)
}
