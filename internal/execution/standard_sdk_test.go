package execution

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func standardFixture(t *testing.T, endpoint, kind, capability string) (*Broker, protocol.Execution, *HTTPDriver) {
	t.Helper()
	b, r, root := brokerFixtureWithRoot(t, &testDriver{})
	library, e := resources.Initialize(root, b.Store)
	if e != nil {
		t.Fatal(e)
	}
	staging, e := videoresult.Initialize(filepath.Join(root, "standard-results"), library)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { staging.Close() })
	d := NewHTTPDriver(b.Catalog, library)
	d.Results = staging
	b.Driver = &StandardGate{Active: d}
	doc, revision, e := b.Catalog.Saved(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	doc.Providers[0].Kind = kind
	doc.Providers[0].BaseURL = endpoint
	doc.Providers[0].Models[0].Capabilities = []string{capability}
	doc.Defaults = map[string]string{capability: "model-test"}
	if _, e = b.Catalog.Save(context.Background(), doc, revision, "", nil); e != nil {
		t.Fatal(e)
	}
	r.Kind = "model"
	r.Capability = capability
	r.Prompt = "standard input"
	return b, r, d
}
func testWAV() []byte {
	b := make([]byte, 76)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], 68)
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], 32)
	return b
}

func TestStandardSDKModalitiesAndDurableVideoContract(t *testing.T) {
	for _, capability := range []string{"chat", "image_generation", "speech_synthesis", "speech_recognition", "video_generation", "audio_generation"} {
		t.Run(capability, func(t *testing.T) {
			var submits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					submits.Add(1)
				}
				switch r.URL.Path {
				case "/v1/chat/completions":
					if capability == "audio_generation" {
						w.Header().Set("Content-Type", "application/json")
						json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "audio": map[string]any{"data": base64.StdEncoding.EncodeToString(testWAV()), "transcript": "audio transcript"}}}}})
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"SDK text\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				case "/v1/images/generations":
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nimage-fixture"))+`"}]}`)
				case "/v1/audio/speech":
					w.Header().Set("Content-Type", "audio/wav")
					w.Write(testWAV())
				case "/v1/audio/transcriptions":
					if e := r.ParseMultipartForm(12 << 20); e != nil {
						t.Error(e)
					}
					file, _, e := r.FormFile("file")
					if e != nil {
						t.Error(e)
					} else {
						file.Close()
					}
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"text":"transcribed","segments":[],"words":[]}`)
				case "/v1/videos":
					if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
						t.Error("video reference not multipart")
					}
					if e := r.ParseMultipartForm(40 << 20); e != nil {
						t.Error(e)
					}
					if r.FormValue("seconds") != "4" {
						t.Error("lost duration")
					}
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"id":"original-video","status":"queued"}`)
				case "/v1/videos/original-video":
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"id":"original-video","status":"completed"}`)
				case "/v1/videos/original-video/content":
					w.Header().Set("Content-Type", "video/mp4")
					io.WriteString(w, "\x00\x00\x00\x18ftypmp42video-fixture")
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			b, r, d := standardFixture(t, server.URL+"/v1", "openai", capability)
			if capability == "speech_recognition" || capability == "video_generation" {
				mime := "audio/wav"
				data := testWAV()
				if capability == "video_generation" {
					mime = "image/png"
					data = []byte("\x89PNG\r\n\x1a\nimage-fixture")
					r.Parameters = map[string]any{"seconds": 4}
				}
				resource, e := d.Resources.Put(context.Background(), bytes.NewReader(data), "reference", mime, "core", "")
				if e != nil {
					t.Fatal(e)
				}
				r.ResourceIDs = []string{resource.ID}
			}
			task, e := b.Submit(context.Background(), r)
			if e != nil {
				t.Fatal(e)
			}
			out := awaitTerminal(t, b, task.ID)
			if out.Status != "completed" {
				t.Fatalf("%s: %s %v", capability, out.Status, out.Error)
			}
			if submits.Load() != 1 {
				t.Fatal("duplicate submission", submits.Load())
			}
			var result struct {
				Resources []protocol.Resource `json:"resources"`
			}
			if e = json.Unmarshal(out.Result, &result); e != nil {
				t.Fatal(e)
			}
			if capability == "image_generation" || capability == "speech_synthesis" || capability == "video_generation" || capability == "audio_generation" {
				if len(result.Resources) != 1 {
					t.Fatalf("missing resource: %s", out.Result)
				}
				f, actual, e := d.Resources.Content(context.Background(), result.Resources[0].ID)
				if e != nil {
					t.Fatal(e)
				}
				f.Close()
				if actual.SHA256 == "" || actual.ByteSize == 0 {
					t.Fatal("resource not verified")
				}
			}
			again, e := b.Submit(context.Background(), r)
			if e != nil || again.ID != task.ID || submits.Load() != 1 {
				t.Fatal("replay submitted again", e)
			}
		})
	}
}

func TestStandardResponsesAndNoAutomaticRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if strings.Contains(r.URL.Path, "responses") {
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["input"] == nil || body["model"] != "test" {
				t.Error("wrong Responses input")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"response\",\"sequence_number\":0}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":1,\"response\":{\"id\":\"r\",\"status\":\"completed\",\"output\":[]}}\n\n")
			return
		}
		w.WriteHeader(503)
		io.WriteString(w, "private-detail")
	}))
	defer server.Close()
	b, r, _ := standardFixture(t, server.URL+"/v1", "openai_responses", "chat")
	task, e := b.Submit(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	out := awaitTerminal(t, b, task.ID)
	if out.Status != "completed" || out.Text != "response" {
		t.Fatal("Responses failed", out.Status, out.Error)
	}
	b2, r2, _ := standardFixture(t, server.URL+"/v1", "openai", "speech_synthesis")
	task, e = b2.Submit(context.Background(), r2)
	if e != nil {
		t.Fatal(e)
	}
	out = awaitTerminal(t, b2, task.ID)
	if out.Status != "interrupted" || calls.Load() != 2 || strings.Contains(string(out.Result), "private-detail") {
		t.Fatal("retried or leaked", out.Status, calls.Load())
	}
}

func TestStandardSDKTruncatedChatKeepsDeltasWithoutConfirmation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n")
	}))
	defer server.Close()
	b, r, _ := standardFixture(t, server.URL+"/v1", "openai", "chat")
	task, e := b.Submit(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	final := awaitTerminal(t, b, task.ID)
	if final.Status != "interrupted" || final.Text != "partial" || final.Outcome != nil {
		t.Fatal("truncated SDK stream falsely confirmed", final.Status, final.Text, final.Outcome)
	}
}

func TestStandardVideoWithoutReferenceUsesMultipartAndNeverResubmits(t *testing.T) {
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posts.Add(1)
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				t.Error("text-to-video must preserve standard multipart encoding")
			}
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				t.Error(e)
			}
			if r.FormValue("prompt") != "standard input" || r.FormValue("model") != "test" {
				t.Error("missing video fields")
			}
			json.NewEncoder(w).Encode(map[string]any{"id": "original-job", "status": "queued"})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/content") {
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "\x00\x00\x00\x18ftypmp42fixture-video")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "original-job", "status": "completed"})
	}))
	defer server.Close()
	b, r, _ := standardFixture(t, server.URL+"/v1", "openai", "video_generation")
	task, e := b.Submit(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	out := awaitTerminal(t, b, task.ID)
	if out.Status != "completed" || posts.Load() != 1 {
		t.Fatal(out.Status, out.Error)
	}
}
