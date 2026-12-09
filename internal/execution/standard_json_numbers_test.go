package execution

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestStandardSDKKeepsWireJSONNumbersAcrossModalities(t *testing.T) {
	for _, tc := range []struct{ kind, capability string }{
		{"openai", "chat"}, {"openai_responses", "chat"},
		{"openai", "speech_synthesis"}, {"openai", "image_generation"}, {"openai", "audio_generation"},
	} {
		t.Run(tc.kind+"/"+tc.capability, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				decoder := json.NewDecoder(r.Body)
				decoder.UseNumber()
				var body map[string]any
				if err := decoder.Decode(&body); err != nil {
					t.Error(err)
					http.Error(w, "invalid JSON", 400)
					return
				}
				for key, want := range map[string]json.Number{"max_tokens": "64", "temperature": "0.25", "seed": "9007199254740993"} {
					number, ok := body[key].(json.Number)
					if !ok || number != want {
						t.Errorf("%s changed type or precision: %T %v", key, body[key], body[key])
						http.Error(w, "number required", 400)
						return
					}
				}
				switch r.URL.Path {
				case "/v1/chat/completions":
					if tc.capability == "audio_generation" {
						w.Header().Set("Content-Type", "application/json")
						io.WriteString(w, `{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","audio":{"data":"`+base64.StdEncoding.EncodeToString(testWAV())+`","transcript":"audio"}}}]}`)
					} else {
						if body["stream"] != true {
							t.Error("lost streaming flag")
						}
						w.Header().Set("Content-Type", "text/event-stream")
						io.WriteString(w, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"number preserved\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					}
				case "/v1/responses":
					if body["stream"] != true {
						t.Error("lost streaming flag")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":1,\"response\":{\"id\":\"r\",\"status\":\"completed\",\"output\":[]}}\n\n")
				case "/v1/audio/speech":
					w.Header().Set("Content-Type", "audio/wav")
					w.Write(testWAV())
				case "/v1/images/generations":
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))+`"}]}`)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			b, request, _ := standardFixture(t, server.URL+"/v1", tc.kind, tc.capability)
			// Public JSON decoders and persisted requests retain these as json.Number.
			request.Parameters = map[string]any{"max_tokens": json.Number("64"), "temperature": json.Number("0.25"), "seed": json.Number("9007199254740993")}
			task, err := b.Submit(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			result := awaitTerminal(t, b, task.ID)
			if result.Status != "completed" {
				t.Fatalf("numeric parameters rejected: %s %v", result.Status, result.Error)
			}
			if calls.Load() != 1 {
				t.Fatalf("unexpected retry: %d", calls.Load())
			}
		})
	}
}
