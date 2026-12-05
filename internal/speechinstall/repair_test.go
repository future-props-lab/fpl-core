package speechinstall

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"testing"
)

type noWeightSource struct {
	source           ArtifactSource
	weightsRequested bool
}

func (s *noWeightSource) Open(ctx context.Context, a localspeech.Artifact) (*os.File, error) {
	if a.Path != "" {
		s.weightsRequested = true
		return nil, errors.New("repair must not fetch weights")
	}
	return s.source.Open(ctx, a)
}
func TestRepairKeepsOldEnvironmentAndNeverFetchesWeights(t *testing.T) {
	op, options, source := prepareFixture(t, localspeech.QwenSmall)
	prepared, e := op.Prepare(context.Background(), options, source, scope())
	if e != nil {
		t.Fatal(e)
	}
	owner := &testOwner{}
	if _, e = prepared.Commit(context.Background(), owner, scope()); e != nil {
		t.Fatal(e)
	}
	installed, e := op.store.Verify(context.Background(), localspeech.QwenSmall, auth)
	if e != nil {
		t.Fatal(e)
	}
	defer installed.Close()
	oldWeight := filepath.Join(op.absolute(), "weights", "model.safetensors")
	oldEnvironment := filepath.Join(op.absolute(), "environment", "installed-module.py")
	oldBytes, _ := os.ReadFile(oldWeight)
	oldModule, _ := os.ReadFile(oldEnvironment)
	request := op.record.Request
	request.TaskID = uuid.NewString()
	request.RequestID = uuid.NewString()
	request.Action = "repair"
	request.ExpectedConfigRevision = 4
	contract, e := op.store.contractFor(request.ModelID, request.Action)
	if e != nil {
		t.Fatal(e)
	}
	repair, e := op.store.begin(context.Background(), request, scope(), contract)
	if e != nil {
		t.Fatal(e)
	}
	defer repair.Close()
	if installed.Check(context.Background(), auth) == nil {
		t.Fatal("ordinary runtime bypassed maintenance gate")
	}
	options.Existing = installed
	guard := &noWeightSource{source: source}
	result, e := repair.Prepare(context.Background(), options, guard, scope())
	if e != nil {
		t.Fatal(e)
	}
	if guard.weightsRequested {
		t.Fatal("repair downloaded weights")
	}
	if _, e = result.Commit(context.Background(), &testOwner{}, scope()); e != nil {
		t.Fatal(e)
	}
	if installed.Check(context.Background(), auth) == nil {
		t.Fatal("old runtime cap survived current generation change")
	}
	current, e := op.store.Verify(context.Background(), localspeech.QwenSmall, auth)
	if e != nil {
		t.Fatal(e)
	}
	defer current.Close()
	config, e := current.RuntimeConfig(context.Background(), auth)
	if e != nil || config.ModelRoot != filepath.Join(repair.absolute(), "weights") {
		t.Fatal("repair not published", e)
	}
	retained, _ := os.ReadFile(oldWeight)
	module, _ := os.ReadFile(oldEnvironment)
	if string(retained) != string(oldBytes) || string(module) != string(oldModule) {
		t.Fatal("repair destroyed previous original/environment")
	}
}
func TestRepairRequiresVerifiedExistingBeforeAnyNewEnvironment(t *testing.T) {
	s := store(t)
	r := request()
	r.Action = "repair"
	op, e := s.Begin(context.Background(), r, scope())
	if e != nil {
		t.Fatal(e)
	}
	defer op.Close()
	if _, e = op.Prepare(context.Background(), PreparationOptions{DependencyPolicy: SourcePinnedPyPI}, nil, scope()); e == nil {
		t.Fatal("repair adopted existing directory")
	}
	if _, e = os.Stat(filepath.Join(op.absolute(), "prepare-issued.json")); !os.IsNotExist(e) {
		t.Fatal("repair wrote before verified old weights")
	}
}
