package videoresult

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

func localWAV(frames int) []byte {
	data := make([]byte, 44+frames*2)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], 1)
	binary.LittleEndian.PutUint32(data[24:28], 24000)
	binary.LittleEndian.PutUint32(data[28:32], 48000)
	binary.LittleEndian.PutUint16(data[32:34], 2)
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:44], uint32(frames*2))
	return data
}
func localSource(t *testing.T, s *Stager, id string, body []byte) (*LocalOriginal, *os.File, string) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	path := filepath.Join(root, "speech.wav")
	if e = os.WriteFile(path, body, 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	expected := LocalExpected{"speech.wav", "audio/wav", int64(len(body)), digest(body)}
	cap, e := s.BindLocalOriginal(context.Background(), id, appID, root, "speech.wav", f, expected, allow, observed)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cap.Close() })
	return cap, f, root
}
func TestLocalActualResourceLibraryRestartNoSourceNeeded(t *testing.T) {
	s, library, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(160)
	cap, caller, root := localSource(t, s, id, body)
	if _, e := json.Marshal(cap); e == nil {
		t.Fatal("cap serialized")
	}
	if strings.Contains(fmt.Sprintf("%+v", cap), root) {
		t.Fatal("cap leaked path")
	}
	got, e := s.MaterializeLocal(context.Background(), id, appID, cap, allow, observed)
	if e != nil || got.Name != "speech.wav" || got.MIMEType != "audio/wav" || got.SHA256 != digest(body) {
		t.Fatal("local publish", e)
	}
	assertOriginal(t, s, id, body)
	cap.Close()
	if _, e = caller.Stat(); e != nil {
		t.Fatal("caller FD closed")
	}
	if _, e = s.MaterializeLocal(context.Background(), id, appID, cap, allow, observed); e == nil {
		t.Fatal("closed capability reused")
	}
	os.Remove(filepath.Join(root, "speech.wav"))
	s.Close()
	s, e = Open(s.path, library)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	again, e := s.Recover(context.Background(), id, appID, allow, observed)
	if e != nil || again != got {
		t.Fatal("recovery required source", e)
	}
	raw, e := os.ReadFile(filepath.Join(s.path, id+".json"))
	if e != nil || bytes.Contains(raw, []byte(root)) {
		t.Fatal("source path persisted")
	}
	if _, e = s.MaterializeMedia(context.Background(), id, appID, "https://example.invalid/anything", allow, observed); e == nil {
		t.Fatal("HTTP adopted local receipt")
	}
}
func TestLocalSourceWAVContractWithStandardLibraryAndNegativeStructures(t *testing.T) {
	// Real Python wave generates the same declared WAV PCM16 shape as the Source
	// soundfile.write(format='WAV', subtype='PCM_16') call. No MLX/inference imports.
	py, e := exec.LookPath("python3")
	if e != nil {
		t.Fatal(e)
	}
	raw, e := exec.Command(py, "-c", "import io,wave,sys\nb=io.BytesIO()\nwith wave.open(b,'wb') as w:\n w.setnchannels(2);w.setsampwidth(2);w.setframerate(24000);w.writeframes(b'\\x00'*400)\nsys.stdout.buffer.write(b.getvalue())").Output()
	if e != nil || validateLocalWAV(bytes.NewReader(raw), int64(len(raw))) != nil {
		t.Fatal("real PCM16 rejected", e)
	}
	vectors := map[string][]byte{}
	for _, name := range []string{"float", "pcm24", "channels", "alignment", "rate", "truncated", "riffsize", "wrongmagic", "emptydata"} {
		vectors[name] = bytes.Clone(localWAV(10))
	}
	binary.LittleEndian.PutUint16(vectors["float"][20:], 3)
	binary.LittleEndian.PutUint16(vectors["pcm24"][34:], 24)
	binary.LittleEndian.PutUint16(vectors["channels"][22:], 0)
	binary.LittleEndian.PutUint16(vectors["alignment"][32:], 3)
	binary.LittleEndian.PutUint32(vectors["rate"][28:], 1)
	vectors["truncated"] = vectors["truncated"][:43]
	vectors["riffsize"][4] = 0
	copy(vectors["wrongmagic"], "RF64")
	binary.LittleEndian.PutUint32(vectors["emptydata"][40:], 0)
	for name, b := range vectors {
		t.Run(name, func(t *testing.T) {
			if validateLocalWAV(bytes.NewReader(b), int64(len(b))) == nil {
				t.Fatal("invalid WAV accepted")
			}
		})
	}
}
func TestLocalBindingRejectsScopePolicyCallerFDAndChangedSources(t *testing.T) {
	for _, mutation := range []string{"different-fd", "relative", "name", "mime", "sha", "size", "public-mode", "symlink", "changed", "root-replaced", "other-task", "other-app", "other-stager"} {
		t.Run(mutation, func(t *testing.T) {
			s, _, _ := fixture(t)
			id := uuid.NewString()
			body := localWAV(20)
			cap, f, root := localSource(t, s, id, body)
			x := cap.binding.Expected
			switch mutation {
			case "different-fd":
				other := filepath.Join(root, "other")
				os.WriteFile(other, body, 0600)
				f, _ = os.Open(other)
				defer f.Close()
			case "relative":
				root = "relative"
			case "name":
				x.Name = "other.wav"
			case "mime":
				x.MIMEType = "audio/ogg"
			case "sha":
				x.SHA256 = digest([]byte("wrong"))
			case "size":
				x.ByteSize++
			case "public-mode":
				os.Chmod(filepath.Join(root, "speech.wav"), 0644)
			case "symlink":
				os.Rename(filepath.Join(root, "speech.wav"), filepath.Join(root, "original"))
				os.Symlink("original", filepath.Join(root, "speech.wav"))
			case "changed":
				body[len(body)-1] = 1
				os.WriteFile(filepath.Join(root, "speech.wav"), body, 0600)
			case "root-replaced":
				os.Rename(root, root+"-old")
				defer os.RemoveAll(root + "-old")
				os.Mkdir(root, 0700)
				os.WriteFile(filepath.Join(root, "speech.wav"), body, 0600)
			case "other-task":
				id = uuid.NewString()
			}
			var e error
			if mutation == "changed" || mutation == "root-replaced" || mutation == "other-task" || mutation == "other-app" || mutation == "other-stager" {
				app := appID
				if mutation == "other-app" {
					app = "other"
				}
				if mutation == "other-stager" {
					s, _, _ = fixture(t)
				}
				_, e = s.MaterializeLocal(context.Background(), id, app, cap, allow, observed)
			} else {
				got, err := s.BindLocalOriginal(context.Background(), id, appID, root, "speech.wav", f, x, allow, observed)
				e = err
				if got != nil {
					got.Close()
				}
			}
			if e == nil {
				t.Fatal("unsafe source accepted")
			}
		})
	}
}
func TestLocalLateRevocationAndObserverFailureKeepCompleteForRecovery(t *testing.T) {
	for _, mode := range []string{"late-read-auth", "complete-observer", "partial-observer", "cancel-partial"} {
		t.Run(mode, func(t *testing.T) {
			s, library, _ := fixture(t)
			id := uuid.NewString()
			body := localWAV(100000)
			cap, _, _ := localSource(t, s, id, body)
			revoked := false
			auth := func(context.Context) error {
				if revoked {
					return errors.New("revoked")
				}
				if mode == "late-read-auth" {
					info, e := os.Stat(filepath.Join(s.path, id+".media"))
					if e == nil && info.Size() == int64(len(body)) {
						revoked = true
						return errors.New("revoked")
					}
				}
				if mode == "cancel-partial" {
					info, e := os.Stat(filepath.Join(s.path, id+".media"))
					if e == nil && info.Size() > 0 {
						return context.Canceled
					}
				}
				return nil
			}
			obs := func(o taskstore.ModelObservation) error {
				var v struct {
					VideoResult record `json:"video_result"`
				}
				json.Unmarshal(o.Private, &v)
				if mode == "complete-observer" && v.VideoResult.Phase == "complete" || mode == "partial-observer" && v.VideoResult.Phase == "partial" {
					return errors.New("observe failed")
				}
				return nil
			}
			if got, e := s.MaterializeLocal(context.Background(), id, appID, cap, auth, obs); e == nil || got.ID != "" {
				t.Fatal("failure published")
			}
			r, _, e := s.load(id, appID)
			if e != nil {
				t.Fatal(e)
			}
			complete := mode == "late-read-auth" || mode == "complete-observer"
			if (r.Phase == "complete") != complete {
				t.Fatal("retained fact lost", r.Phase)
			}
			if f, _, e := library.Content(context.Background(), ResourceID(id)); e == nil {
				f.Close()
				t.Fatal("published before confirmation")
			}
			if complete {
				assertOriginal(t, s, id, body)
				if _, e = s.Recover(context.Background(), id, appID, allow, observed); e != nil {
					t.Fatal(e)
				}
			} else {
				if _, e = s.MaterializeLocal(context.Background(), id, appID, cap, allow, observed); e == nil {
					t.Fatal("partial recopied")
				}
				if _, e = s.Recover(context.Background(), id, appID, allow, observed); e == nil {
					t.Fatal("partial recovered")
				}
			}
		})
	}
}
func TestLocalUnknownPutNeverRetriesAndKnownAckSurvives(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprint(committed), func(t *testing.T) {
			s, library, _ := fixture(t)
			id := uuid.NewString()
			body := localWAV(40)
			cap, _, _ := localSource(t, s, id, body)
			wrapper := &wrappedResources{Resources: library}
			wrapper.put = func(ctx context.Context, r io.Reader, name, mime, app, id string) (protocol.Resource, error) {
				if committed {
					got, e := library.Put(ctx, r, name, mime, app, id)
					if e != nil {
						return got, e
					}
					return got, errors.New("lost ack")
				}
				return protocol.Resource{}, errors.New("unknown")
			}
			s.resources = wrapper
			_, e := s.MaterializeLocal(context.Background(), id, appID, cap, allow, observed)
			if (e == nil) != committed {
				t.Fatal("wrong confirmation", e)
			}
			s.Close()
			s, e = Open(s.path, wrapper)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			_, e = s.Recover(context.Background(), id, appID, allow, observed)
			if (e == nil) != committed || wrapper.puts.Load() != 1 {
				t.Fatal("replayed Put", e)
			}
			assertOriginal(t, s, id, body)
		})
	}
}
func TestLocalPolicyCannotBeForgedByTransportString(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(30)
	cap, _, _ := localSource(t, s, id, body)
	if _, e := s.MaterializeLocal(context.Background(), id, appID, cap, allow, observed); e != nil {
		t.Fatal(e)
	}
	r, _, _ := s.load(id, appID)
	r.LocalOriginal = nil
	raw, _ := json.Marshal(r)
	os.WriteFile(filepath.Join(s.path, id+".json"), raw, 0600)
	if _, e := s.Recover(context.Background(), id, appID, allow, observed); e == nil {
		t.Fatal("string policy alone accepted")
	}
}
func TestLocalConcurrentPublicationAndClose(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	body := localWAV(20)
	cap, _, _ := localSource(t, s, id, body)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.MaterializeLocal(context.Background(), id, appID, cap, allow, observed)
		}()
	}
	wg.Wait()
	assertOriginal(t, s, id, body)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = cap.Close() }()
	}
	wg.Wait()
}
