package localspeech

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJobMarkerChangeAndExistingOutputNeverAdopted(t *testing.T) {
	for _, mode := range []string{"marker", "output", "root"} {
		t.Run(mode, func(t *testing.T) {
			a := syntheticRuntime(t, QwenSmall, protocolWorker)
			s := supervisor(t, Options{RequestTimeout: time.Second})
			p, j := preparedJob(t, privateRoot(t), QwenSmall, "hello")
			switch mode {
			case "marker":
				write(t, filepath.Join(j.path, ".speech-job.json"), []byte(`{}`), 0600)
			case "output":
				write(t, filepath.Join(j.path, "speech.wav"), []byte("sole existing original"), 0600)
			case "root":
				old := j.path + "-old"
				if e := os.Rename(j.path, old); e != nil {
					t.Fatal(e)
				}
				os.Mkdir(j.path, 0700)
			}
			if _, e := s.Run(context.Background(), scope(j), p, a, j); e == nil {
				t.Fatal("existing or changed job adopted")
			}
			if countLines(filepath.Join(a.environment, "requests")) != 0 {
				t.Fatal("unsafe job dispatched")
			}
		})
	}
}
func TestResponseKnownFailureAndStrictSuccessfulMetadata(t *testing.T) {
	p, e := Prepare("local_qwen_tts", QwenSmall, "x", json.RawMessage(`{"reference_text":"r"}`), []Reference{{"ref", "audio/wav"}})
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{`{"ok":null}`, `{"ok":true,"sample_rate":"24000"}`, `{"ok":true,"sample_rate":24000,"duration_seconds":"NaN","elapsed_seconds":0,"peak_memory_bytes":1,"process_peak_memory_bytes":2}`} {
		state, _, e := parseResponse([]byte(raw), p)
		if e == nil || state != "unconfirmed" {
			t.Fatal("malformed reply became known")
		}
	}
	state, metrics, e := parseResponse([]byte(`{"ok":false,"message":"private failure"}`), p)
	if e == nil || state != "failed" || len(metrics) != 0 {
		t.Fatal("known failure lost")
	}
}
