package speechexecution

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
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
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/google/uuid"
)

// This subprocess is a test-only protocol engine, not an attested ML runtime.
// It exchanges actual stdio through Kit and writes a genuine PCM16 WAV.
func TestSpeechWorker(t *testing.T) {
	if os.Getenv("FPL_TEST_SPEECH_WORKER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		os.Exit(2)
	}
	var request struct{ Path, Mode string }
	if json.Unmarshal(scanner.Bytes(), &request) != nil {
		os.Exit(3)
	}
	if request.Mode == "cancel" {
		time.Sleep(time.Minute)
		os.Exit(4)
	}
	if request.Mode == "failed" {
		io.WriteString(os.Stdout, "{\"ok\":false}\n")
		os.Exit(0)
	}
	file, e := os.OpenFile(request.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		os.Exit(5)
	}
	raw := pcmWAV()
	if _, e = file.Write(raw); e != nil {
		os.Exit(6)
	}
	if file.Sync() != nil || file.Close() != nil {
		os.Exit(7)
	}
	response := map[string]any{"ok": true, "sample_rate": 24000, "duration_seconds": 0.001, "elapsed_seconds": 0.01, "peak_memory_bytes": 0, "process_peak_memory_bytes": 10}
	if request.Mode == "zonos" {
		response["seed"] = 7
		response["clone_mode"] = "embedding"
		response["emotion"] = "neutral"
		response["controls"] = nil
	}
	json.NewEncoder(os.Stdout).Encode(response)
	os.Exit(0)
}
func pcmWAV() []byte {
	raw := make([]byte, 92)
	copy(raw, "RIFF")
	binary.LittleEndian.PutUint32(raw[4:], uint32(len(raw)-8))
	copy(raw[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(raw[16:], 16)
	binary.LittleEndian.PutUint16(raw[20:], 1)
	binary.LittleEndian.PutUint16(raw[22:], 1)
	binary.LittleEndian.PutUint32(raw[24:], 24000)
	binary.LittleEndian.PutUint32(raw[28:], 48000)
	binary.LittleEndian.PutUint16(raw[32:], 2)
	binary.LittleEndian.PutUint16(raw[34:], 16)
	copy(raw[36:], "data")
	binary.LittleEndian.PutUint32(raw[40:], 48)
	return raw
}

type syntheticRuntime struct {
	root, model, mode string
	calls             atomic.Int32
	resolves          atomic.Int32
	notReady          atomic.Bool
	started           chan struct{}
	after             func()
}

func (r *syntheticRuntime) JobRoot(context.Context, string) (string, error) { return r.root, nil }

// The adapter below supplies the Runtime JobRoot method without overloading
// RuntimeProvider.JobRoot; both refer to the same explicit test-owned root.
type syntheticEngine struct{ owner *syntheticRuntime }

func (r *syntheticEngine) ModelID() string { return r.owner.model }
func (r *syntheticEngine) JobRoot() string { return r.owner.root }
func (r *syntheticEngine) Check(context.Context) error {
	if r.owner.notReady.Load() {
		return unavailable()
	}
	return nil
}

type syntheticProvider struct{ r *syntheticRuntime }

func (p syntheticProvider) Resolve(ctx context.Context, model string) (Runtime, error) {
	p.r.resolves.Add(1)
	if p.r.notReady.Load() || model != p.r.model {
		return nil, unavailable()
	}
	return &syntheticEngine{p.r}, nil
}
func (p syntheticProvider) JobRoot(ctx context.Context, model string) (string, error) {
	if model != p.r.model {
		return "", unavailable()
	}
	return p.r.root, nil
}

type syntheticResult struct {
	o    localspeech.Observation
	root string
}

func (r *syntheticResult) Observation() localspeech.Observation { return r.o }
func (r *syntheticResult) Close() error                         { return nil }
func (r *syntheticResult) Original(ctx context.Context, auth func(context.Context) error) (string, string, *os.File, localspeech.OutputSummary, error) {
	if e := auth(ctx); e != nil {
		return "", "", nil, localspeech.OutputSummary{}, e
	}
	if r.o.Output == nil {
		return "", "", nil, localspeech.OutputSummary{}, errors.New("missing")
	}
	f, e := os.Open(filepath.Join(r.root, "speech.wav"))
	return r.root, "speech.wav", f, *r.o.Output, e
}
func (r *syntheticEngine) Run(ctx context.Context, scope localspeech.Scope, p localspeech.Prepared, j *localspeech.Job) (RuntimeResult, error) {
	owner := r.owner
	owner.calls.Add(1)
	root := filepath.Join(owner.root, scope.TaskID)
	markerPath := filepath.Join(root, ".speech-job.json")
	raw, e := os.ReadFile(markerPath)
	if e != nil {
		return nil, e
	}
	var marker map[string]json.RawMessage
	if json.Unmarshal(raw, &marker) != nil {
		return nil, errors.New("marker")
	}
	var o localspeech.Observation
	if json.Unmarshal(marker["observation"], &o) != nil {
		return nil, errors.New("observation")
	}
	snapshot, _ := p.Snapshot()
	o.PreparedSHA256 = digest(snapshot)
	o.State = "issued"
	o.Attempted = true
	persist := func() error {
		b, _ := o.PrivateJSON()
		marker["observation"] = b
		marker["prepared_sha256"], _ = json.Marshal(o.PreparedSHA256)
		raw, _ := json.Marshal(marker)
		f, e := os.OpenFile(markerPath, os.O_WRONLY|os.O_TRUNC, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(raw)
		se := f.Sync()
		ce := f.Close()
		return errors.Join(e, se, ce)
	}
	if e = persist(); e != nil {
		return nil, e
	}
	if e = scope.Observe(o); e != nil {
		return &syntheticResult{o, root}, e
	}
	if e = scope.Authorize(ctx); e != nil {
		return &syntheticResult{o, root}, e
	}
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	session, e := process.StartDuplex(ctx, process.DuplexOptions{Executable: exe, Args: []string{"-test.run=^TestSpeechWorker$"}, Dir: root, Env: []string{"FPL_TEST_SPEECH_WORKER=1"}, GracePeriod: time.Millisecond})
	if e != nil {
		return &syntheticResult{o, root}, e
	}
	defer session.Close()
	request, _ := json.Marshal(map[string]string{"Path": filepath.Join(root, "speech.wav"), "Mode": owner.mode})
	request = append(request, '\n')
	if _, e = session.Stdin().Write(request); e != nil {
		return &syntheticResult{o, root}, e
	}
	session.Stdin().Close()
	if owner.started != nil {
		close(owner.started)
	}
	line, readErr := bufio.NewReader(io.LimitReader(session.Stdout(), 65537)).ReadBytes('\n')
	_, waitErr := session.Wait()
	o.State = "unconfirmed"
	if readErr == nil && waitErr == nil {
		var fields map[string]json.RawMessage
		if json.Unmarshal(line, &fields) == nil {
			if string(fields["ok"]) == "false" {
				o.State = "failed"
			} else if string(fields["ok"]) == "true" {
				o.State = "completed"
				delete(fields, "ok")
				o.Metrics, _ = json.Marshal(fields)
				content, _ := os.ReadFile(filepath.Join(root, "speech.wav"))
				o.Output = &localspeech.OutputSummary{Name: "speech.wav", MIMEType: "audio/wav", ByteSize: int64(len(content)), SHA256: digest(content)}
			}
		}
	}
	if owner.mode == "cleanup" {
		o.CleanupUnconfirmed = true
	}
	if owner.mode == "partial" {
		o.State = "unconfirmed"
	}
	if e = persist(); e != nil {
		return &syntheticResult{o, root}, e
	}
	if e = scope.Observe(o); e != nil {
		return &syntheticResult{o, root}, e
	}
	if owner.mode == "stale" {
		old := o
		o.CleanupUnconfirmed = true
		if e = persist(); e != nil {
			return nil, e
		}
		if e = scope.Observe(o); e != nil {
			return nil, e
		}
		return &syntheticResult{old, root}, errors.New("stale result")
	}
	if owner.after != nil {
		owner.after()
	}
	if owner.mode == "late" || owner.mode == "cleanup" || owner.mode == "partial" {
		return &syntheticResult{o, root}, errors.New("late result failure")
	}
	if e = scope.Authorize(ctx); e != nil {
		return &syntheticResult{o, root}, e
	}
	return &syntheticResult{o, root}, errors.Join(readErr, waitErr)
}

type fixture struct {
	ctx     context.Context
	root    string
	store   *taskstore.Store
	cat     catalog.Catalog
	library *resources.Library
	stager  *videoresult.Stager
	driver  *Driver
	runtime *syntheticRuntime
	broker  *execution.Broker
	request protocol.Execution
	revoked atomic.Bool
}

func setup(t *testing.T, mode string) *fixture {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	ctx := taskstore.WithCredential(context.Background(), "synthetic-credential")
	store, e := taskstore.Initialize(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	cipher, e := secrets.Initialize(root)
	if e != nil {
		t.Fatal(e)
	}
	cat := catalog.Catalog{Store: store, Cipher: cipher}
	_, e = cat.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "speech-test", Name: "Speech", Kind: "local_qwen_tts", Enabled: true, Models: []catalog.Model{{ID: "model-test", Slug: localspeech.QwenSmall, Enabled: true, Capabilities: []string{"speech_synthesis"}}}}}}, 0, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	library, e := resources.Initialize(root, store)
	if e != nil {
		t.Fatal(e)
	}
	reference, e := library.Put(ctx, bytes.NewReader(pcmWAV()), "reference.wav", "audio/wav", "visual", "")
	if e != nil {
		t.Fatal(e)
	}
	stager, e := videoresult.Initialize(filepath.Join(root, "results"), library)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { stager.Close() })
	jobRoot := filepath.Join(root, "jobs")
	if e = os.Mkdir(jobRoot, 0700); e != nil {
		t.Fatal(e)
	}
	f := &fixture{ctx: ctx, root: root, store: store, cat: cat, library: library, stager: stager, runtime: &syntheticRuntime{root: jobRoot, model: localspeech.QwenSmall, mode: mode}}
	auth := func(ctx context.Context, app string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.revoked.Load() || app != "visual" {
			return errors.New("revoked")
		}
		return nil
	}
	f.driver = &Driver{References: library, Results: stager, Runtime: syntheticProvider{f.runtime}, Authorize: auth}
	f.broker = execution.New(store, cat, f.driver)
	f.broker.Authorize = auth
	f.broker.AuthorizeCredential = func(ctx context.Context, _ string) error { return auth(ctx, "visual") }
	t.Cleanup(func() { f.broker.Close() })
	f.request = protocol.Execution{RequestID: uuid.NewString(), ApplicationID: "visual", Kind: "local", Capability: "speech_synthesis", ConnectionID: "speech-test", Model: localspeech.QwenSmall, Prompt: "private prompt", Parameters: map[string]any{"reference_text": "private reference"}, ResourceIDs: []string{reference.ID}}
	return f
}
func waitTask(t *testing.T, f *fixture, id string, match func(taskstore.Task) bool) taskstore.Task {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		v, e := f.store.Task(f.ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		if match(v) {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	v, _ := f.store.Task(f.ctx, id)
	t.Fatalf("task did not settle: status=%s error=%v", v.Status, v.Error)
	return v
}
func terminal(t *testing.T, f *fixture, id string) taskstore.Task {
	return waitTask(t, f, id, func(v taskstore.Task) bool { return taskstore.Terminal(v.Status) })
}
func submit(t *testing.T, f *fixture) taskstore.Task {
	t.Helper()
	v, e := f.broker.Submit(f.ctx, f.request)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func restartBroker(t *testing.T, f *fixture) {
	t.Helper()
	if e := f.broker.Close(); e != nil {
		t.Fatal(e)
	}
	b := execution.New(f.store, f.cat, f.driver)
	b.Authorize = f.broker.Authorize
	b.AuthorizeCredential = f.broker.AuthorizeCredential
	f.broker = b
}

func TestBrokerSpeechSuccessReplayAndPrivateFacts(t *testing.T) {
	f := setup(t, "")
	task := submit(t, f)
	done := terminal(t, f, task.ID)
	if done.Status != "completed" || done.Outcome == nil {
		t.Fatalf("not completed: %s %v", done.Status, done.Error)
	}
	if bytes.Contains(done.Result, []byte(f.root)) || bytes.Contains(done.Result, []byte("private prompt")) || bytes.Contains(done.Result, []byte("private reference")) {
		t.Fatal("private input leaked")
	}
	var result struct {
		Resources []protocol.Resource `json:"resources"`
		Metrics   struct {
			OK bool `json:"ok"`
		} `json:"metrics"`
	}
	if json.Unmarshal(done.Result, &result) != nil || !result.Metrics.OK || len(result.Resources) != 1 || result.Resources[0].Name != "speech.wav" || result.Resources[0].SHA256 != digest(pcmWAV()) {
		t.Fatal("Source output contract")
	}
	evidence, e := f.store.ModelEvidence(f.ctx, task.ID)
	if e != nil {
		t.Fatal(e)
	}
	var c catalog.Connection
	json.Unmarshal(done.Connection, &c)
	_, latest, e := recoveryFacts(done.Request, c, done.ID, evidence.Records())
	if e != nil || latest.State != "completed" {
		t.Fatalf("private facts: %v", e)
	}
	replay, e := f.broker.Submit(f.ctx, f.request)
	if e != nil || replay.ID != task.ID || f.runtime.calls.Load() != 1 {
		t.Fatal("replayed engine")
	}
}
func TestBrokerAdmissionFailsBeforeReadyOrForeignReference(t *testing.T) {
	for _, kind := range []string{"not-ready", "missing-proof", "wrong-owner", "not-audio", "multi", "late-auth"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t, "")
			switch kind {
			case "not-ready":
				f.runtime.notReady.Store(true)
			case "missing-proof":
				f.driver.Runtime = unreadyProvider{f.runtime.root}
			case "wrong-owner", "not-audio":
				app, mime := "other", "audio/wav"
				if kind == "not-audio" {
					app, mime = "visual", "image/png"
				}
				ref, e := f.library.Put(f.ctx, bytes.NewReader(pcmWAV()), "other", mime, app, "")
				if e != nil {
					t.Fatal(e)
				}
				f.request.ResourceIDs = []string{ref.ID}
			case "multi":
				f.request.ResourceIDs = append(f.request.ResourceIDs, f.request.ResourceIDs[0])
			case "late-auth":
				f.driver.References = referenceHook{f.library, func() { f.revoked.Store(true) }}
			}
			if _, e := f.broker.Submit(f.ctx, f.request); e == nil {
				t.Fatal("admitted invalid speech")
			} else if kind == "missing-proof" || kind == "not-ready" {
				var p *fault.Error
				if !errors.As(e, &p) || p.Status != 503 {
					t.Fatalf("not 503: %v", e)
				}
			}
			if _, exists, e := f.store.Replay(f.ctx, f.request); e != nil || exists || f.runtime.calls.Load() != 0 {
				t.Fatal("invalid request created task")
			}
			entries, e := os.ReadDir(f.runtime.root)
			if e != nil || len(entries) != 0 {
				t.Fatal("invalid request created job")
			}
		})
	}
}

type unreadyProvider struct{ root string }

func (p unreadyProvider) Resolve(context.Context, string) (Runtime, error) {
	return &ConfiguredRuntime{Model: localspeech.QwenSmall, Root: p.root}, nil
}
func (p unreadyProvider) JobRoot(context.Context, string) (string, error) { return p.root, nil }

type referenceHook struct {
	References
	hook func()
}

func (r referenceHook) Content(ctx context.Context, id string) (*os.File, protocol.Resource, error) {
	f, v, e := r.References.Content(ctx, id)
	r.hook()
	return f, v, e
}

func TestLateResultRecoveryIsLocalAndWeightsIndependent(t *testing.T) {
	f := setup(t, "late")
	task := submit(t, f)
	done := terminal(t, f, task.ID)
	if done.Outcome != nil || done.Status != "interrupted" {
		t.Fatalf("unknown became outcome: %s", done.Status)
	}
	restartBroker(t, f)
	f.runtime.notReady.Store(true)
	calls := f.runtime.resolves.Load()
	if _, e := f.broker.Reconcile(f.ctx, task.ID); e != nil {
		t.Fatal(e)
	}
	done = waitTask(t, f, task.ID, func(v taskstore.Task) bool { return v.Outcome != nil })
	if done.Outcome.Status != "completed" || f.runtime.calls.Load() != 1 || f.runtime.resolves.Load() != calls {
		t.Fatalf("recovery: status=%s error=%v calls=%d resolves=%d/%d", done.Status, done.Error, f.runtime.calls.Load(), f.runtime.resolves.Load(), calls)
	}
}
func TestLateRevocationRetainsOriginalWithoutPublishing(t *testing.T) {
	f := setup(t, "")
	f.runtime.after = func() { f.revoked.Store(true) }
	task := submit(t, f)
	done := terminal(t, f, task.ID)
	if done.Outcome != nil {
		t.Fatal("late revoked result published")
	}
	if _, e := os.Stat(filepath.Join(f.runtime.root, task.ID, "speech.wav")); e != nil {
		t.Fatal("sole original lost")
	}
	restartBroker(t, f)
	f.revoked.Store(false)
	f.runtime.notReady.Store(true)
	if _, e := f.broker.Reconcile(f.ctx, task.ID); e != nil {
		t.Fatal(e)
	}
	done = waitTask(t, f, task.ID, func(v taskstore.Task) bool { return v.Outcome != nil })
	if done.Outcome.Status != "completed" || f.runtime.calls.Load() != 1 {
		t.Fatalf("recovery: status=%s error=%v calls=%d", done.Status, done.Error, f.runtime.calls.Load())
	}
}
func TestConfirmedFailureAndCancellation(t *testing.T) {
	t.Run("failed", func(t *testing.T) {
		f := setup(t, "failed")
		done := terminal(t, f, submit(t, f).ID)
		if done.Status != "failed" || done.Outcome == nil || done.Error.Code != "speech_generation_rejected" {
			t.Fatal("known failure treated unknown")
		}
	})
	t.Run("cancel", func(t *testing.T) {
		f := setup(t, "cancel")
		f.runtime.started = make(chan struct{})
		task := submit(t, f)
		select {
		case <-f.runtime.started:
		case <-time.After(5 * time.Second):
			t.Fatal("worker not started")
		}
		if _, e := f.broker.Cancel(f.ctx, task.ID); e != nil {
			t.Fatal(e)
		}
		restartBroker(t, f)
		done := terminal(t, f, task.ID)
		if done.Outcome != nil {
			t.Fatal("cancel invented definitive result")
		}
		if f.runtime.calls.Load() != 1 {
			t.Fatal("cancel retried")
		}
		if _, e := f.broker.Reconcile(f.ctx, task.ID); e != nil {
			t.Fatal(e)
		}
		restartBroker(t, f)
		if f.runtime.calls.Load() != 1 {
			t.Fatal("reconcile replayed cancelled engine")
		}
	})
}
func TestCleanupAndPartialRemainHeld(t *testing.T) {
	for _, mode := range []string{"cleanup", "partial"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, mode)
			task := submit(t, f)
			terminal(t, f, task.ID)
			restartBroker(t, f)
			if e := reconcile(t, f, task.ID); e == nil {
				t.Fatal("unknown result recovered")
			}
			restartBroker(t, f)
			done, _ := f.store.Task(f.ctx, task.ID)
			if done.Outcome != nil || f.runtime.calls.Load() != 1 {
				t.Fatal("unknown original published or replayed")
			}
		})
	}
}
func TestDirectDriverCannotMintTaskAuthority(t *testing.T) {
	f := setup(t, "")
	c := catalog.Connection{Kind: "local_qwen_tts"}
	_, e := f.driver.ExecuteObserved(f.ctx, f.request, c, nil, func(taskstore.ModelObservation) error { return nil })
	if e == nil || f.runtime.calls.Load() != 0 {
		t.Fatal("executed without owned authority")
	}
}

func TestEachSourceDefinitionAndTypedSnapshot(t *testing.T) {
	for _, model := range []string{localspeech.QwenSmall, localspeech.QwenLarge, localspeech.Zonos} {
		t.Run(model, func(t *testing.T) {
			f := setup(t, "")
			f.runtime.model = model
			f.request.Model = model
			kind := "local_qwen_tts"
			if model == localspeech.Zonos {
				kind = "local_zonos_tts"
				f.runtime.mode = "zonos"
				f.request.Parameters = map[string]any{"seed": json.Number("7.0"), "emotion_strength": json.Number("0.5")}
			}
			doc, revision, e := f.cat.Saved(f.ctx)
			if e != nil {
				t.Fatal(e)
			}
			doc.Providers[0].Kind = kind
			doc.Providers[0].Models[0].Slug = model
			if _, e = f.cat.Save(f.ctx, doc, revision, "", nil); e != nil {
				t.Fatal(e)
			}
			before, _ := json.Marshal(f.request)
			task := submit(t, f)
			done := terminal(t, f, task.ID)
			if done.Outcome == nil || done.Outcome.Status != "completed" {
				t.Fatalf("definition failed: %v", done.Error)
			}
			after, _ := json.Marshal(f.request)
			if !bytes.Equal(before, after) {
				t.Fatal("original request changed")
			}
			if model == localspeech.Zonos {
				evidence, e := f.store.ModelEvidence(f.ctx, task.ID)
				if e != nil {
					t.Fatal(e)
				}
				found := false
				for _, record := range evidence.Records() {
					var env envelope
					json.Unmarshal(record.Private, &env)
					if env.Stage == "speech_prepared" {
						if !bytes.Contains(env.Facts, []byte(`"seed":7`)) || bytes.Contains(env.Facts, []byte(`"seed":7.0`)) {
							t.Fatal("typed seed not normalized")
						}
						found = true
					}
				}
				if !found {
					t.Fatal("no frozen snapshot")
				}
				if !bytes.Contains(done.Result, []byte(`"seed":7`)) || !bytes.Contains(done.Result, []byte(`"controls":null`)) {
					t.Fatal("Source Zonos metrics missing")
				}
			}
		})
	}
}

func TestConfiguredRuntimeRejectsUnboundAttestation(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	supervisor, e := localspeech.NewSupervisor(localspeech.Options{})
	if e != nil {
		t.Fatal(e)
	}
	defer supervisor.Close()
	// A zero, unbound attestation is deliberately not a forged ready proof.
	r := &ConfiguredRuntime{Model: localspeech.QwenSmall, Root: root, Attestation: new(localspeech.Attestation), Supervisor: supervisor}
	if e = r.Check(context.Background()); e == nil {
		t.Fatal("unbound model admitted")
	}
}

var _ execution.ContextValidator = (*Driver)(nil)
var _ execution.ObservedDriver = (*Driver)(nil)
var _ execution.ObservedRecoverer = (*Driver)(nil)
var _ LocalSink = (*videoresult.Stager)(nil)
var _ Runtime = (*ConfiguredRuntime)(nil)
var _ RuntimeResult = localspeech.Result{}
