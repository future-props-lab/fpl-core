package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestStandardVideoMultimodalOrderedMultipartAndRecovery(t *testing.T) {
	var creates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/videos":
			creates.Add(1)
			reader, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			fields := map[string]string{}
			names := []string{}
			data := []string{}
			for {
				p, e := reader.NextPart()
				if e == io.EOF {
					break
				}
				if e != nil {
					t.Error(e)
					return
				}
				v, _ := io.ReadAll(p)
				if p.FileName() == "" {
					if _, ok := fields[p.FormName()]; ok {
						t.Error("duplicate field", p.FormName())
					}
					fields[p.FormName()] = string(v)
				} else {
					names = append(names, p.FormName())
					data = append(data, string(v))
				}
				p.Close()
			}
			for k, want := range map[string]string{"seconds": "6", "width": "1344", "seed": "9007199254740993", "prompt": "standard input"} {
				if fields[k] != want {
					t.Errorf("%s=%q want %q", k, fields[k], want)
				}
			}
			for _, k := range []string{"mode", "duration", "workflow_parameters", "reference_asset_ids", "audio_asset_ids", "video_asset_ids"} {
				if _, exists := fields[k]; exists {
					t.Error("internal field sent", k)
				}
			}
			if !reflect.DeepEqual(names, []string{"image[]", "image[]", "audio[]", "video[]"}) || !reflect.DeepEqual(data, []string{"image-two", "image-one", "audio", "video"}) {
				t.Error("reference order/bytes lost", names, data)
			}
			io.WriteString(w, `{"id":"original-video","status":"queued"}`)
		case "/v1/videos/original-video":
			io.WriteString(w, `{"id":"original-video","status":"completed"}`)
		case "/v1/videos/original-video/content":
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "\x00\x00\x00\x18ftypmp42video-fixture")
		default:
			t.Error("unexpected endpoint", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	broker, request, driver := standardFixture(t, server.URL+"/v1", "openai", "video_generation")
	ids := []string{}
	for i, value := range []string{"image-one", "image-two", "audio", "video"} {
		mime := []string{"image/png", "image/png", "audio/wav", "video/mp4"}[i]
		resource, err := driver.Resources.Put(context.Background(), bytes.NewBufferString(value), value, mime, "core", "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, resource.ID)
	}
	request.ResourceIDs = ids
	request.Parameters = map[string]any{"mode": "reference", "duration": json.Number("6"), "workflow_parameters": map[string]any{"width": json.Number("1344"), "seed": json.Number("9007199254740993")}, "reference_asset_ids": []string{ids[1], ids[0]}, "audio_asset_ids": []string{ids[2]}, "video_asset_ids": []string{ids[3]}}
	task, err := broker.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	result := awaitTerminal(t, broker, task.ID)
	if result.Status != "completed" {
		t.Fatal(result.Status, result.Error)
	}
	replay, err := broker.Submit(context.Background(), request)
	if err != nil || replay.ID != task.ID || creates.Load() != 1 {
		t.Fatal("replayed video creation", creates.Load(), err)
	}
}
func TestStandardVideoInputRejectsUnownedAmbiguousAndConflictingParameters(t *testing.T) {
	for _, params := range []map[string]any{
		{"reference_asset_ids": []string{"foreign"}},
		{"reference_asset_ids": []string{"a", "a"}},
		{"duration": 4, "seconds": 5},
		{"workflow_parameters": map[string]any{"api_key": "secret"}},
		{"reference_asset_ids": []string{"a"}},
	} {
		if _, _, err := standardVideoInput(protocol.Execution{Parameters: params, ResourceIDs: []string{"a", "b"}}); err == nil {
			t.Fatalf("accepted invalid input %v", params)
		}
	}
}
func TestDeclaredWorkflowConstraintsFailBeforePaidCall(t *testing.T) {
	request := protocol.Execution{Model: "U06-9图3音频-V5", Prompt: "移动镜头", Parameters: map[string]any{"duration": 2}}
	if err := validateStandardVideoModel(request, map[string]int{}, 0); err == nil {
		t.Fatal("accepted 2 second workflow")
	}
	request.Parameters["duration"] = 6
	if err := validateStandardVideoModel(request, map[string]int{"image": 5, "audio": 2, "video": 1}, 0); err == nil {
		t.Fatal("U06 accepted video reference")
	}
	request.Model = "U17-9图1视频3音频V1-api"
	if err := validateStandardVideoModel(request, map[string]int{"image": 5, "audio": 2, "video": 1}, 0); err != nil {
		t.Fatal(err)
	}
}
