package localspeech

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

const protocolWorker = `import json,os,pathlib,sys,time,wave
root=pathlib.Path(sys.argv[-1]);trace=root/'starts'
with trace.open('a') as f: f.write(str(os.getpid())+'\n')
assert not os.environ.get('SYNTHETIC_HOST_SECRET')
assert os.environ['PYTHONDONTWRITEBYTECODE']=='1' and sys.dont_write_bytecode
assert os.environ['HF_HUB_OFFLINE']=='1' and os.environ['TRANSFORMERS_OFFLINE']=='1'
for line in sys.stdin:
 b=json.loads(line);out=pathlib.Path(b['output_path']);text=b['text']
 with (root/'requests').open('a') as f: f.write(text+'\n')
 if text=='sleep': time.sleep(20)
 if text=='partial':
  out.write_bytes(b'RIFFpartial');time.sleep(20)
 if text=='fail':
  print(json.dumps(dict(ok=False,message='synthetic private error')),flush=True);continue
 with wave.open(str(out),'wb') as w:
  w.setnchannels(1);w.setsampwidth(2);w.setframerate(24000);w.writeframes(bytes(400))
 result=dict(ok=True,sample_rate=24000,duration_seconds=200/24000,elapsed_seconds=.01,peak_memory_bytes=100,process_peak_memory_bytes=200)
 if 'clone_mode' in b: result.update(seed=b['seed'],clone_mode=b['clone_mode'],emotion=b['emotion'],controls=None)
 if text=='bad': print('not json',flush=True);continue
 if text=='oversized': print('x'*65537,flush=True);continue
 if text=='path': result['output_path']='/outside'
 print(json.dumps(result),flush=True)
`

func syntheticRuntime(t *testing.T, model, program string) *Attestation {
	t.Helper()
	root := privateRoot(t)
	worker := filepath.Join(root, "worker.py")
	write(t, worker, []byte(program), 0600)
	py, e := exec.LookPath("python3")
	if e != nil {
		t.Fatal(e)
	}
	py, e = filepath.Abs(py)
	if e != nil {
		t.Fatal(e)
	}
	target, e := filepath.EvalSymlinks(py)
	if e != nil {
		t.Fatal(e)
	}
	held, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	rootInfo, _ := held.Stat(".")
	f, _ := os.Open(worker)
	info, _ := f.Stat()
	a := &Attestation{model: model, worker: worker, executable: target, executableLink: py, environment: root, verify: func(context.Context, EnvironmentSpec) error { return nil }, roots: []heldRoot{{root, held, rootInfo}}, files: []heldFile{{worker, f, info}}}
	t.Cleanup(func() { a.Close() })
	return a
}
func preparedJob(t *testing.T, parent, model, prompt string) (Prepared, *Job) {
	t.Helper()
	id := uuid.NewString()
	source := filepath.Join(privateRoot(t), "ref")
	raw := []byte("synthetic reference already checked by owner")
	write(t, source, raw, 0600)
	f, e := os.Open(source)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	j, e := CreateJob(context.Background(), parent, id, "visual", f, ReferenceFacts{"ref", "audio/wav", int64(len(raw)), sha(raw)}, func(context.Context) error { return nil })
	if j != nil {
		t.Cleanup(func() { j.Close() })
	}
	if e != nil {
		t.Fatal(e)
	}
	kind := "local_qwen_tts"
	if model == Zonos {
		kind = "local_zonos_tts"
	}
	p, e := Prepare(kind, model, prompt, json.RawMessage(`{"reference_text":"参考"}`), []Reference{{"ref", "audio/wav"}})
	if e != nil {
		t.Fatal(e)
	}
	return p, j
}
func scope(j *Job) Scope {
	return Scope{TaskID: j.record.Observation.TaskID, ApplicationID: j.record.Observation.ApplicationID, Authorize: func(context.Context) error { return nil }, Observe: func(Observation) error { return nil }}
}
func supervisor(t *testing.T, o Options) *Supervisor {
	t.Helper()
	s, e := NewSupervisor(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func countLines(path string) int {
	raw, _ := os.ReadFile(path)
	return len(strings.Fields(string(raw)))
}

func TestActualStdioOutputNoReplayAndIdle(t *testing.T) {
	t.Setenv("SYNTHETIC_HOST_SECRET", "must-not-reach-child")
	a := syntheticRuntime(t, QwenSmall, protocolWorker)
	s := supervisor(t, Options{IdleTimeout: 40 * time.Millisecond, RequestTimeout: 3 * time.Second})
	parent := privateRoot(t)
	p, j := preparedJob(t, parent, QwenSmall, "hello")
	r, e := s.Run(context.Background(), scope(j), p, a, j)
	if e != nil || r.Observation().State != "completed" {
		t.Fatal("stdio result", e)
	}
	root, relative, f, expected, e := r.Original(context.Background(), scope(j).Authorize)
	if e != nil || root != j.path || relative != "speech.wav" || expected.Name != "speech.wav" || expected.ByteSize != 444 {
		t.Fatal("fixed original", e)
	}
	f.Close()
	if _, e = s.Run(context.Background(), scope(j), p, a, j); e == nil {
		t.Fatal("same job replayed")
	}
	if countLines(filepath.Join(a.environment, "requests")) != 1 {
		t.Fatal("duplicate inference")
	}
	time.Sleep(100 * time.Millisecond)
	p2, j2 := preparedJob(t, parent, QwenSmall, "next")
	if _, e = s.Run(context.Background(), scope(j2), p2, a, j2); e != nil {
		t.Fatal(e)
	}
	if countLines(filepath.Join(a.environment, "starts")) != 2 {
		t.Fatal("idle worker retained")
	}
}
func TestWorkerSwitchAndConcurrentSerialJobs(t *testing.T) {
	a := syntheticRuntime(t, QwenSmall, protocolWorker)
	b := syntheticRuntime(t, Zonos, protocolWorker)
	s := supervisor(t, Options{RequestTimeout: 3 * time.Second})
	parent := privateRoot(t)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		p, j := preparedJob(t, parent, QwenSmall, strconv.Itoa(i))
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.Run(context.Background(), scope(j), p, a, j); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if countLines(filepath.Join(a.environment, "starts")) != 1 {
		t.Fatal("multiple simultaneous workers")
	}
	p, j := preparedJob(t, parent, Zonos, "zonos")
	r, e := s.Run(context.Background(), scope(j), p, b, j)
	if e != nil || r.Observation().State != "completed" {
		t.Fatal("model switch", e)
	}
	if countLines(filepath.Join(b.environment, "starts")) != 1 {
		t.Fatal("new runtime not started")
	}
}
func TestCancelTimeoutBadFrameFailureAndPartialAreRetained(t *testing.T) {
	for _, mode := range []string{"sleep", "partial", "bad", "oversized", "fail", "path"} {
		t.Run(mode, func(t *testing.T) {
			a := syntheticRuntime(t, QwenSmall, protocolWorker)
			s := supervisor(t, Options{RequestTimeout: 150 * time.Millisecond})
			p, j := preparedJob(t, privateRoot(t), QwenSmall, mode)
			started := time.Now()
			r, e := s.Run(context.Background(), scope(j), p, a, j)
			if e == nil || time.Since(started) > 5*time.Second {
				t.Fatal("unknown wait or response accepted", e)
			}
			expected := "unconfirmed"
			if mode == "fail" {
				expected = "failed"
			}
			if r.Observation().State != expected {
				t.Fatal("wrong known state", r.Observation().State)
			}
			if _, _, f, _, e := r.Original(context.Background(), scope(j).Authorize); e == nil {
				f.Close()
				t.Fatal("unknown got delivery authority")
			}
			if _, e = os.Stat(filepath.Join(j.path, "speech.wav")); e != nil {
				t.Fatal("partial output removed")
			}
			if _, e = s.Run(context.Background(), scope(j), p, a, j); e == nil {
				t.Fatal("unknown job replayed")
			}
		})
	}
}
func TestLateRevocationAndObserverFailurePreservePositiveFact(t *testing.T) {
	for _, mode := range []string{"revoke", "observer"} {
		t.Run(mode, func(t *testing.T) {
			a := syntheticRuntime(t, QwenSmall, protocolWorker)
			s := supervisor(t, Options{RequestTimeout: 3 * time.Second})
			p, j := preparedJob(t, privateRoot(t), QwenSmall, "hello")
			sc := scope(j)
			revoked := false
			sc.Authorize = func(context.Context) error {
				if revoked {
					return errors.New("revoked")
				}
				return nil
			}
			sc.Observe = func(o Observation) error {
				if o.State == "completed" {
					if mode == "revoke" {
						revoked = true
					} else {
						return errors.New("observer")
					}
				}
				return nil
			}
			r, e := s.Run(context.Background(), sc, p, a, j)
			if e == nil || r.Observation().State != "completed" || r.Observation().Output == nil {
				t.Fatal("positive fact erased", e)
			}
			raw, e := r.Observation().PrivateJSON()
			if e != nil || strings.Contains(string(raw), j.path) || strings.Contains(string(raw), "reference_path") {
				t.Fatal("private paths in observation")
			}
			if _, e = json.Marshal(r); e == nil {
				t.Fatal("result serialized")
			}
		})
	}
}
func TestAuthorizeMayCloseSupervisorWithoutDeadlock(t *testing.T) {
	a := syntheticRuntime(t, QwenSmall, protocolWorker)
	s := supervisor(t, Options{RequestTimeout: 3 * time.Second})
	p, j := preparedJob(t, privateRoot(t), QwenSmall, "sleep")
	sc := scope(j)
	closed := false
	sc.Authorize = func(context.Context) error {
		if countLines(filepath.Join(a.environment, "requests")) > 0 && !closed {
			closed = true
			if e := s.Close(); e != nil {
				t.Fatal(e)
			}
		}
		return nil
	}
	start := time.Now()
	if _, e := s.Run(context.Background(), sc, p, a, j); e == nil || !closed || time.Since(start) > 5*time.Second {
		t.Fatal("reentrant close blocked", e)
	}
}
