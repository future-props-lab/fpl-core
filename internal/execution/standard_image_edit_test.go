package execution

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestStandardImageEditSendsUniqueFieldsAndOrderedResourceFiles(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/images/edits" {
			t.Errorf("unexpected image edit path %s", r.URL.Path)
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			http.Error(w, "multipart required", 400)
			return
		}
		fields := map[string][]string{}
		names := []string{}
		contents := [][]byte{}
		for {
			part, e := reader.NextPart()
			if e == io.EOF {
				break
			}
			if e != nil {
				t.Error(e)
				return
			}
			data, e := io.ReadAll(part)
			if e != nil {
				t.Error(e)
				return
			}
			if part.FileName() != "" {
				names = append(names, part.FileName())
				contents = append(contents, data)
			} else {
				fields[part.FormName()] = append(fields[part.FormName()], string(data))
			}
			part.Close()
		}
		if len(fields) != 5 {
			t.Errorf("unexpected multipart fields %v", fields)
		}
		for name, values := range fields {
			if len(values) != 1 {
				t.Errorf("multipart field %s appeared %d times: %v", name, len(values), values)
			}
		}
		for key, want := range map[string]string{"prompt": "standard input", "model": "test", "n": "1", "size": "256x256", "seed": "9007199254740993"} {
			if len(fields[key]) != 1 || fields[key][0] != want {
				t.Errorf("wrong multipart %s: %v", key, fields[key])
			}
		}
		if len(names) != 2 || names[0] != "first.png" || names[1] != "second.png" || !bytes.Equal(contents[0], []byte("\x89PNG\r\n\x1a\nfirst")) || !bytes.Equal(contents[1], []byte("\x89PNG\r\n\x1a\nsecond")) {
			t.Errorf("resource uploads changed order or bytes: %v", names)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\noutput-fixture"))+`"}]}`)
	}))
	defer server.Close()
	b, request, driver := standardFixture(t, server.URL+"/v1", "openai", "image_generation")
	for _, name := range []string{"first", "second"} {
		resource, err := driver.Resources.Put(context.Background(), bytes.NewReader([]byte("\x89PNG\r\n\x1a\n"+name)), name+".png", "image/png", "core", "")
		if err != nil {
			t.Fatal(err)
		}
		request.ResourceIDs = append(request.ResourceIDs, resource.ID)
	}
	request.Parameters = map[string]any{"n": json.Number("1"), "size": "256x256", "seed": json.Number("9007199254740993")}
	request.Parameters["reference_asset_ids"] = append([]string(nil), request.ResourceIDs...)
	request.ResourceIDs[0], request.ResourceIDs[1] = request.ResourceIDs[1], request.ResourceIDs[0]
	task, err := b.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	result := awaitTerminal(t, b, task.ID)
	if result.Status != "completed" {
		t.Fatalf("image edit failed: %s %v", result.Status, result.Error)
	}
	replay, err := b.Submit(context.Background(), request)
	if err != nil || replay.ID != task.ID || calls.Load() != 1 {
		t.Fatalf("image edit replay resubmitted: calls=%d err=%v", calls.Load(), err)
	}
}
