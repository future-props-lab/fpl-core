package speechexecution

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/protocol"
)

type observingRecovery struct {
	*Driver
	done chan error
}

func (d *observingRecovery) RecoverObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery execution.ModelRecovery, observe modeldelivery.Observer) (json.RawMessage, error) {
	raw, e := d.Driver.RecoverObserved(ctx, r, c, recovery, observe)
	d.done <- e
	return raw, e
}
func reconcile(t *testing.T, f *fixture, id string) error {
	t.Helper()
	d := &observingRecovery{f.driver, make(chan error, 1)}
	f.broker.Driver = d
	if _, e := f.broker.Reconcile(f.ctx, id); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-d.done:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("recovery did not reach driver")
		return nil
	}
}
func retainedFacts(t *testing.T, f *fixture, task taskstore.Task) (attemptFacts, localspeech.Observation) {
	t.Helper()
	evidence, e := f.store.ModelEvidence(f.ctx, task.ID)
	if e != nil {
		t.Fatal(e)
	}
	var c catalog.Connection
	json.Unmarshal(task.Connection, &c)
	a, o, e := recoveryFacts(task.Request, c, task.ID, evidence.Records())
	if e != nil {
		t.Fatal(e)
	}
	return a, o
}

func TestRecoveryRejectsChangedOrMissingOriginalWithoutReexecution(t *testing.T) {
	for _, variant := range []string{"missing", "modified", "marker", "root", "prepared", "job-id"} {
		t.Run(variant, func(t *testing.T) {
			f := setup(t, "late")
			task := submit(t, f)
			done := terminal(t, f, task.ID)
			restartBroker(t, f)
			path := filepath.Join(f.runtime.root, task.ID, "speech.wav")
			switch variant {
			case "missing":
				if e := os.Remove(path); e != nil {
					t.Fatal(e)
				}
			case "modified":
				if e := os.WriteFile(path, []byte("damaged"), 0600); e != nil {
					t.Fatal(e)
				}
			case "marker":
				if e := os.WriteFile(filepath.Join(f.runtime.root, task.ID, ".speech-job.json"), []byte(`{}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "root":
				f.runtime.root = filepath.Join(f.root, "other-jobs")
				if e := os.Mkdir(f.runtime.root, 0700); e != nil {
					t.Fatal(e)
				}
			case "prepared", "job-id":
				_, o := retainedFacts(t, f, done)
				if variant == "prepared" {
					o.PreparedSHA256 = digest([]byte("other"))
				} else {
					o.JobID = "00000000-0000-4000-8000-000000000001"
				}
				raw, _ := o.PrivateJSON()
				if e := save(func(v taskstore.ModelObservation) error { _, e := f.store.ObserveModel(f.ctx, done, v); return e }, "speech_local", raw, true); e != nil {
					t.Fatal(e)
				}
			}
			if e := reconcile(t, f, task.ID); e == nil {
				t.Fatal("accepted changed original")
			}
			restartBroker(t, f)
			current, _ := f.store.Task(f.ctx, task.ID)
			if current.Outcome != nil || f.runtime.calls.Load() != 1 {
				t.Fatal("changed original published/reexecuted")
			}
		})
	}
}

// Resources commits exactly once but loses its acknowledgement. The single
// publisher's read-only reconciliation, not another Put/Run, must recover it.
type lostAckResources struct {
	videoresult.Resources
	puts    atomic.Int32
	visible atomic.Bool
}

func (r *lostAckResources) Put(ctx context.Context, in io.Reader, name, mime, app, id string) (protocol.Resource, error) {
	r.puts.Add(1)
	v, e := r.Resources.Put(ctx, in, name, mime, app, id)
	if e != nil {
		return v, e
	}
	return v, errors.New("synthetic lost acknowledgement")
}
func (r *lostAckResources) Content(ctx context.Context, id string) (*os.File, protocol.Resource, error) {
	if r.puts.Load() > 0 && !r.visible.Load() {
		return nil, protocol.Resource{}, errors.New("synthetic resource lookup unavailable")
	}
	return r.Resources.Content(ctx, id)
}
func TestUnknownPublicationRecoversExistingResourceWithoutSource(t *testing.T) {
	f := setup(t, "")
	if e := f.stager.Close(); e != nil {
		t.Fatal(e)
	}
	library := &lostAckResources{Resources: f.library}
	stage, e := videoresult.Open(filepath.Join(f.root, "results"), library)
	if e != nil {
		t.Fatal(e)
	}
	defer stage.Close()
	f.driver.Results = stage
	task := submit(t, f)
	done := terminal(t, f, task.ID)
	if done.Outcome != nil {
		t.Fatal("unknown Put acknowledged")
	}
	restartBroker(t, f)
	if library.puts.Load() != 1 {
		t.Fatal("unexpected Put count")
	}
	if e = os.Remove(filepath.Join(f.runtime.root, task.ID, "speech.wav")); e != nil {
		t.Fatal(e)
	}
	f.runtime.notReady.Store(true)
	library.visible.Store(true)
	if e = reconcile(t, f, task.ID); e != nil {
		t.Fatal(e)
	}
	done = waitTask(t, f, task.ID, func(v taskstore.Task) bool { return v.Outcome != nil })
	if done.Outcome.Status != "completed" || library.puts.Load() != 1 || f.runtime.calls.Load() != 1 {
		t.Fatal("publication retried original work")
	}
}

func TestLatestCleanupPrecedesExistingStagerReceipt(t *testing.T) {
	f := setup(t, "")
	if e := f.stager.Close(); e != nil {
		t.Fatal(e)
	}
	library := &lostAckResources{Resources: f.library}
	stage, e := videoresult.Open(filepath.Join(f.root, "results"), library)
	if e != nil {
		t.Fatal(e)
	}
	defer stage.Close()
	f.driver.Results = stage
	task := submit(t, f)
	done := terminal(t, f, task.ID)
	restartBroker(t, f)
	_, o := retainedFacts(t, f, done)
	o.CleanupUnconfirmed = true
	raw, _ := o.PrivateJSON()
	if e = save(func(v taskstore.ModelObservation) error { _, e := f.store.ObserveModel(f.ctx, done, v); return e }, "speech_local", raw, true); e != nil {
		t.Fatal(e)
	}
	if e = reconcile(t, f, task.ID); e == nil || e.Error() != "speech_cleanup_unconfirmed" {
		t.Fatalf("latest cleanup ignored: %v", e)
	}
	restartBroker(t, f)
	current, _ := f.store.Task(f.ctx, task.ID)
	if current.Outcome != nil || library.puts.Load() != 1 {
		t.Fatal("cleanup bypassed by ready receipt")
	}
}

type failObserveDriver struct {
	*Driver
	stage string
}

func (d failObserveDriver) ExecuteObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit, observe modeldelivery.Observer) (json.RawMessage, error) {
	return d.Driver.ExecuteObserved(ctx, r, c, emit, func(o taskstore.ModelObservation) error {
		var tag struct {
			Stage string `json:"stage"`
		}
		json.Unmarshal(o.Private, &tag)
		if tag.Stage == d.stage {
			return errors.New("synthetic observation write failure")
		}
		if d.stage == "completed" && tag.Stage == "speech_local" {
			var env envelope
			var facts localspeech.Observation
			json.Unmarshal(o.Private, &env)
			json.Unmarshal(env.Facts, &facts)
			if facts.State == "completed" {
				return errors.New("synthetic completed observation write failure")
			}
		}
		return observe(o)
	})
}
func TestFailedDurableObservationNeverGivesExecutionOrPublicationAuthority(t *testing.T) {
	for _, stage := range []string{"speech_prepared", "speech_attempt", "speech_local", "completed"} {
		t.Run(stage, func(t *testing.T) {
			f := setup(t, "")
			f.broker.Driver = failObserveDriver{f.driver, stage}
			task := submit(t, f)
			done := terminal(t, f, task.ID)
			if done.Outcome != nil {
				t.Fatal("observer failure became definitive")
			}
			if stage != "speech_local" && stage != "completed" && f.runtime.calls.Load() != 0 {
				t.Fatal("ran after lost preparation/attempt")
			}
			if stage == "completed" {
				if _, e := os.Stat(filepath.Join(f.runtime.root, task.ID, "speech.wav")); e != nil {
					t.Fatal("completed original lost")
				}
			}
			restartBroker(t, f)
			if e := reconcile(t, f, task.ID); e == nil {
				t.Fatal("missing trusted evidence recovered")
			}
			restartBroker(t, f)
			if fd, _, e := f.library.Content(f.ctx, videoresult.ResourceID(task.ID)); e == nil {
				fd.Close()
				t.Fatal("published without observation")
			}
		})
	}
}

func TestReturnedOlderCompletionCannotOverrideCleanup(t *testing.T) {
	f := setup(t, "stale")
	task := submit(t, f)
	done := terminal(t, f, task.ID)
	if done.Outcome != nil || done.Error.Code != "speech_observation_conflict" {
		t.Fatal("older returned result replaced latest")
	}
	restartBroker(t, f)
	_, o := retainedFacts(t, f, done)
	if !o.CleanupUnconfirmed {
		t.Fatal("latest cleanup lost")
	}
	if e := reconcile(t, f, task.ID); e == nil || e.Error() != "speech_cleanup_unconfirmed" {
		t.Fatal("older completed recovery accepted")
	}
}

type fallbackDriver struct{ validates, executes, recovers int }

func (d *fallbackDriver) Validate(protocol.Execution, catalog.Connection) error {
	d.validates++
	return nil
}
func (d *fallbackDriver) Execute(context.Context, protocol.Execution, catalog.Connection, execution.Emit) (json.RawMessage, error) {
	d.executes++
	return json.RawMessage(`{"fallback":true}`), nil
}
func (d *fallbackDriver) RecoverObserved(context.Context, protocol.Execution, catalog.Connection, execution.ModelRecovery, modeldelivery.Observer) (json.RawMessage, error) {
	d.recovers++
	return json.RawMessage(`{"fallback":true}`), nil
}
func TestNonSpeechFallbackDoesNotRequireSpeechPorts(t *testing.T) {
	fallback := new(fallbackDriver)
	d := &Driver{Fallback: fallback}
	ctx := context.Background()
	r := protocol.Execution{}
	c := catalog.Connection{Kind: "openai"}
	if d.ValidateContext(ctx, r, c) != nil {
		t.Fatal("fallback blocked")
	}
	if _, e := d.ExecuteObserved(ctx, r, c, nil, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := d.RecoverObserved(ctx, r, c, execution.ModelRecovery{}, nil); e != nil {
		t.Fatal(e)
	}
	if fallback.validates != 1 || fallback.executes != 1 || fallback.recovers != 1 {
		t.Fatal("fallback not delegated")
	}
}
func TestCoreOwnedAudioReference(t *testing.T) {
	f := setup(t, "")
	ref, e := f.library.Put(f.ctx, bytes.NewReader(pcmWAV()), "core.wav", "audio/wav", "core", "")
	if e != nil {
		t.Fatal(e)
	}
	f.request.ResourceIDs = []string{ref.ID}
	done := terminal(t, f, submit(t, f).ID)
	if done.Outcome == nil || done.Outcome.Status != "completed" {
		t.Fatal("core resource rejected")
	}
}

type failedReference struct{ fd *os.File }

func (r failedReference) Content(context.Context, string) (*os.File, protocol.Resource, error) {
	return r.fd, protocol.Resource{}, errors.New("read unconfirmed")
}

type failedOriginal struct{ fd *os.File }

func (r failedOriginal) Observation() localspeech.Observation { return localspeech.Observation{} }
func (r failedOriginal) Close() error                         { return nil }
func (r failedOriginal) Original(context.Context, func(context.Context) error) (string, string, *os.File, localspeech.OutputSummary, error) {
	return "", "", r.fd, localspeech.OutputSummary{}, errors.New("read unconfirmed")
}
func TestPartialReadHandlesAreClosed(t *testing.T) {
	auth := func(context.Context) error { return nil }
	ctx := context.Background()
	for _, kind := range []string{"reference", "original"} {
		t.Run(kind, func(t *testing.T) {
			f, e := os.CreateTemp(t.TempDir(), "partial")
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			d := &Driver{References: failedReference{f}}
			if kind == "reference" {
				_, _, e = d.reference(ctx, protocol.Execution{ResourceIDs: []string{"ref"}}, auth)
			} else {
				_, e = d.deliver(ctx, modeldelivery.Scope{Authorize: auth}, failedOriginal{f}, localspeech.Observation{}, "")
			}
			if e == nil {
				t.Fatal("partial accepted")
			}
			if _, e = f.Stat(); !errors.Is(e, os.ErrClosed) {
				t.Fatal("partial FD leaked")
			}
		})
	}
}
