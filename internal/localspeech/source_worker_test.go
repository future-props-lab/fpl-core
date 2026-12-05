package localspeech

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
)

const sourceMocks = `import pathlib,sys,types,wave
def write_wav(path,audio,rate,*,format,subtype):
 assert format=='WAV' and subtype=='PCM_16'
 with wave.open(path,'wb') as w:
  w.setnchannels(1);w.setsampwidth(2);w.setframerate(rate);w.writeframes(bytes(len(audio)*2))
mx=types.SimpleNamespace(get_peak_memory=lambda:100,reset_peak_memory=lambda:None)
np=types.SimpleNamespace(asarray=lambda x,dtype=None:x,concatenate=lambda p:sum(p,[]),int32=int)
def generate(**kw):
 assert pathlib.Path(kw['ref_audio']).is_file() and kw['ref_text']=='参考'
 return [types.SimpleNamespace(audio=[0.0]*200,sample_rate=24000)]
model=types.SimpleNamespace(generate=generate)
class Engine:
 @staticmethod
 def load(path,*,zac,normalizer):
  assert str(path).endswith('gguf/backbone-ptq.gguf') and str(zac[0]).endswith('gguf/zac-keep2.gguf')
  return types.SimpleNamespace(has_reference_encoder=True,speaker_encoder=types.SimpleNamespace(embed=lambda pcm:[1.,2.]),steer_bundle=True,reference_encoder=lambda:types.SimpleNamespace(encode=lambda pcm,max_seconds:[1,2]),decoder=types.SimpleNamespace(sample_rate=24000))
class Scheduler:
 def __init__(self,engine,batch): assert batch==2
 def start(self,warmup): assert warmup==False
 def stop(self): pass
 def submit(self,fn,*args): return types.SimpleNamespace(result=lambda:fn(*args))
 def synthesize(self,request,*,speaker):
  assert request['language']=='cmn'
  return types.SimpleNamespace(pcm=[0.0]*200,seed=request['seed'])
class Speaker:
 def __init__(self,mode,**kw): assert mode in ('embedding','reference')
def decode_pcm(data,max_seconds): assert data and max_seconds==30; return [0.,.1]
modules={'mlx':types.SimpleNamespace(core=mx),'mlx.core':mx,'numpy':np,'soundfile':types.SimpleNamespace(write=write_wav),'mlx_audio.tts.utils':types.SimpleNamespace(load_model=lambda p:model),'torch':types.SimpleNamespace(from_numpy=lambda x:x),'zonos3.tokenizer.textnorm':types.SimpleNamespace(load_normalizer=lambda:object()),'zonos3.tts.plan':types.SimpleNamespace(Speaker=Speaker),'zonos3_mlx.audio_io':types.SimpleNamespace(decode_pcm=decode_pcm),'zonos3_mlx.engine':types.SimpleNamespace(Engine=Engine),'zonos3_mlx.scheduler':types.SimpleNamespace(Scheduler=Scheduler)}
sys.modules.update(modules)
`

func TestExtractedWorkersActualStdioThroughOriginalPublisher(t *testing.T) {
	for _, model := range []string{QwenSmall, QwenLarge, Zonos} {
		t.Run(model, func(t *testing.T) {
			family := "qwen"
			if model == Zonos {
				family = "zonos"
			}
			source, e := filepath.Abs("../../engines/local-speech/" + family + "/worker.py")
			if e != nil {
				t.Fatal(e)
			}
			literal, _ := json.Marshal(source)
			program := sourceMocks + "\nexec(compile(pathlib.Path(" + string(literal) + ").read_text(), 'standalone-worker', 'exec'), {'__name__':'__main__'})\n"
			a := syntheticRuntime(t, model, program)
			s := supervisor(t, Options{RequestTimeout: 3 * time.Second})
			p, j := preparedJob(t, privateRoot(t), model, "你好")
			if model == Zonos {
				p, e = Prepare("local_zonos_tts", Zonos, "你好", json.RawMessage(`{"reference_text":"参考","clone_mode":"reference","emotion":"happy","emotion_strength":"0.3","seed":"17.0"}`), []Reference{{"ref", "audio/wav"}})
				if e != nil {
					t.Fatal(e)
				}
			}
			r, e := s.Run(context.Background(), scope(j), p, a, j)
			if e != nil || r.Observation().State != "completed" {
				t.Fatal("actual Source worker protocol failed", e)
			}
			root, relative, fd, x, e := r.Original(context.Background(), scope(j).Authorize)
			if e != nil {
				t.Fatal(e)
			}
			defer fd.Close()
			profile := privateRoot(t)
			store, e := taskstore.Initialize(context.Background(), profile)
			if e != nil {
				t.Fatal(e)
			}
			defer store.Close()
			library, e := resources.Initialize(profile, store)
			if e != nil {
				t.Fatal(e)
			}
			stager, e := videoresult.Initialize(filepath.Join(profile, "results"), library)
			if e != nil {
				t.Fatal(e)
			}
			defer stager.Close()
			observe := func(taskstore.ModelObservation) error { return nil }
			cap, e := stager.BindLocalOriginal(context.Background(), scope(j).TaskID, "visual", root, relative, fd, videoresult.LocalExpected{Name: x.Name, MIMEType: x.MIMEType, ByteSize: x.ByteSize, SHA256: x.SHA256}, scope(j).Authorize, observe)
			if e != nil {
				t.Fatal(e)
			}
			defer cap.Close()
			resource, e := stager.MaterializeLocal(context.Background(), scope(j).TaskID, "visual", cap, scope(j).Authorize, observe)
			if e != nil || resource.Name != "speech.wav" || resource.MIMEType != "audio/wav" || resource.ByteSize != 444 || resource.SHA256 != x.SHA256 {
				t.Fatal("Source output could not publish", e)
			}
			if _, e = os.Stat(filepath.Join(j.path, "speech.wav")); e != nil {
				t.Fatal("engine sole original deleted")
			}
		})
	}
}
