package videoresult

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

func TestLocalSourceWorkerDeclaredWAVContract(t *testing.T) {
	// Execute the real standalone Source worker with synthetic MLX/numpy and a
	// wave-backed soundfile boundary. This proves its requested format/subtype and
	// line result, not libsndfile, weights, actual MLX, inference or memory capacity.
	source, e := filepath.Abs("../../maintenance/reference-python/dsh_core_worker/extracted/host/local_models/worker.py")
	if e != nil {
		t.Fatal(e)
	}
	py, e := exec.LookPath("python3")
	if e != nil {
		t.Fatal(e)
	}
	output := filepath.Join(t.TempDir(), "source.wav")
	script := `import ast,contextlib,io,json,sys,types,wave
source,output=sys.argv[1:]
with open(source) as f: tree=ast.parse(f.read(),filename=source)
def write(path,audio,rate,*,format,subtype):
 assert path==output and format=='WAV' and subtype=='PCM_16'
 with wave.open(path,'wb') as w:
  w.setnchannels(1);w.setsampwidth(2);w.setframerate(rate);w.writeframes(bytes(len(audio)*2))
mx=types.SimpleNamespace(get_peak_memory=lambda:100)
model=types.SimpleNamespace(generate=lambda **kw:[types.SimpleNamespace(audio=[0.,.1],sample_rate=24000)])
for name,value in {'mlx':types.SimpleNamespace(core=mx),'mlx.core':mx,'numpy':types.SimpleNamespace(asarray=lambda x:x,concatenate=lambda p:p[0]),'soundfile':types.SimpleNamespace(write=write),'mlx_audio.tts.utils':types.SimpleNamespace(load_model=lambda p:model)}.items(): sys.modules[name]=value
sys.stdin=io.StringIO(json.dumps(dict(text='你好',language='Chinese',reference_path='synthetic.wav',reference_text='参考',output_path=output))+'\n')
sys.argv=['worker.py','synthetic-model']
ns={'__name__':'contract_oracle'}
exec(compile(tree,source,'exec'),ns)
ns['run']()
`
	raw, e := exec.Command(py, "-I", "-c", script, source, output).Output()
	if e != nil {
		t.Fatal("Source worker contract failed", e)
	}
	var facts struct {
		OK         bool `json:"ok"`
		SampleRate int  `json:"sample_rate"`
	}
	if json.Unmarshal(raw, &facts) != nil || !facts.OK || facts.SampleRate != 24000 {
		t.Fatal("Source result shape differs")
	}
	body, e := os.ReadFile(output)
	if e != nil || validateLocalWAV(bytes.NewReader(body), int64(len(body))) != nil {
		t.Fatal("Source WAV policy differs", e)
	}
}

func TestLocalLimitAndUnknownLeafAreRejectedBeforeRead(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(20)
	cap, f, root := localSource(t, s, id, body)
	for _, x := range []LocalExpected{{"speech.wav", "audio/wav", resources.MaxBytes + 1, digest(body)}, {"speech.wav", "audio/wav", 0, digest(body)}} {
		if got, e := s.BindLocalOriginal(context.Background(), id, appID, root, "speech.wav", f, x, allow, observed); e == nil {
			got.Close()
			t.Fatal("bad bound accepted")
		}
	}
	for _, name := range []string{"../speech.wav", "other.wav", "/speech.wav", "speech.wav/child"} {
		if got, e := s.BindLocalOriginal(context.Background(), id, appID, root, name, f, cap.binding.Expected, allow, observed); e == nil {
			got.Close()
			t.Fatal("uncontrolled source path")
		}
	}
	if e := new(LocalOriginal).Close(); e != nil {
		t.Fatal(e)
	}
}

func TestLocalWAVAncillaryChunkBudget(t *testing.T) {
	base := localWAV(20)
	for _, count := range []int{1, 4097} {
		body := append([]byte{}, base[:36]...)
		for i := 0; i < count; i++ {
			body = append(body, []byte("JUNK\x00\x00\x00\x00")...)
		}
		body = append(body, base[36:]...)
		binary.LittleEndian.PutUint32(body[4:8], uint32(len(body)-8))
		err := validateLocalWAV(bytes.NewReader(body), int64(len(body)))
		if (err == nil) != (count == 1) {
			t.Fatal("unexpected ancillary chunk bound", count, err)
		}
	}
}

func TestLocalSourceMutationDuringTransferRetainsButDoesNotPublish(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(100000)
	cap, _, root := localSource(t, s, id, body)
	changed := false
	auth := func(context.Context) error {
		info, e := os.Stat(filepath.Join(s.path, id+".media"))
		if e == nil && info.Size() > 0 && !changed {
			changed = true
			altered := bytes.Clone(body)
			altered[len(altered)-1] = 1
			if e = os.WriteFile(filepath.Join(root, "speech.wav"), altered, 0600); e != nil {
				t.Fatal(e)
			}
		}
		return nil
	}
	if _, e := s.MaterializeLocal(context.Background(), id, appID, cap, auth, observed); e == nil || !changed {
		t.Fatal("source mutation accepted")
	}
	r, _, e := s.load(id, appID)
	if e != nil || r.Phase != "partial" {
		t.Fatal("unverified bytes lost", e)
	}
	if _, e = s.Recover(context.Background(), id, appID, allow, observed); e == nil {
		t.Fatal("unverified bytes promoted")
	}
	if f, _, e := library.Content(context.Background(), ResourceID(id)); e == nil {
		f.Close()
		t.Fatal("mutated source published")
	}
	if _, e = os.Stat(filepath.Join(s.path, id+".media")); e != nil {
		t.Fatal("sole partial deleted")
	}
}

func TestLocalLatePublicationRevocationHasOnePutAndPrivateRecovery(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(20)
	cap, _, _ := localSource(t, s, id, body)
	revoked := false
	wrapper := &wrappedResources{Resources: library}
	wrapper.put = func(ctx context.Context, r io.Reader, n, m, a, id string) (protocol.Resource, error) {
		got, e := library.Put(ctx, r, n, m, a, id)
		revoked = true
		return got, e
	}
	s.resources = wrapper
	auth := func(context.Context) error {
		if revoked {
			return errors.New("revoked")
		}
		return nil
	}
	if got, e := s.MaterializeLocal(context.Background(), id, appID, cap, auth, observed); e == nil || got.ID != "" {
		t.Fatal("late resource leaked")
	}
	revoked = false
	got, e := s.Recover(context.Background(), id, appID, auth, observed)
	if e != nil || got.Name != "speech.wav" || wrapper.puts.Load() != 1 {
		t.Fatal("late result not recovered", e)
	}
}

func TestLocalConcurrentIndependentCapabilitiesCannotReplaceOriginal(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(40)
	first, f, root := localSource(t, s, id, body)
	second, e := s.BindLocalOriginal(context.Background(), id, appID, root, "speech.wav", f, first.binding.Expected, allow, observed)
	if e != nil {
		t.Fatal(e)
	}
	defer second.Close()
	wrapper := &wrappedResources{Resources: library}
	wrapper.put = library.Put
	s.resources = wrapper
	var wg sync.WaitGroup
	for _, cap := range []*LocalOriginal{first, second} {
		wg.Add(1)
		go func(o *LocalOriginal) {
			defer wg.Done()
			_, _ = s.MaterializeLocal(context.Background(), id, appID, o, allow, observed)
		}(cap)
	}
	wg.Wait()
	if wrapper.puts.Load() != 1 {
		t.Fatal("concurrent publication count", wrapper.puts.Load())
	}
	assertOriginal(t, s, id, body)
}

func TestLocalCompleteObservationDoesNotContainSourcePaths(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	cap, _, root := localSource(t, s, id, localWAV(30))
	observations := 0
	obs := func(o taskstore.ModelObservation) error {
		observations++
		if bytes.Contains(o.Private, []byte(root)) || len(o.Partial) != 0 || o.Interrupted || o.Problem != nil {
			t.Fatal("source paths or false outcome leaked")
		}
		return nil
	}
	if _, e := s.MaterializeLocal(context.Background(), id, appID, cap, allow, obs); e != nil {
		t.Fatal(e)
	}
	if observations < 3 {
		t.Fatal("missing durable stage observations")
	}
}
