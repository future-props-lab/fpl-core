package localspeech

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestSourceParametersAndFrozenSnapshot(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_parameters.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Source  string `json:"source"`
		SHA     string `json:"source_sha256"`
		Vectors []struct {
			Name, Model, Prompt string
			Parameters          json.RawMessage
			Accepted            bool
			Output              json.RawMessage
		}
	}
	if json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("bad vectors")
	}
	source, e := os.ReadFile("../../" + fixture.Source)
	if e != nil || sha(source) != fixture.SHA {
		t.Fatal("Source DTO changed; regenerate with pinned Pydantic")
	}
	for _, v := range fixture.Vectors {
		t.Run(v.Model+"/"+v.Name, func(t *testing.T) {
			kind := "local_qwen_tts"
			if v.Model == Zonos {
				kind = "local_zonos_tts"
			}
			original := bytes.Clone(v.Parameters)
			p, e := Prepare(kind, v.Model, v.Prompt, v.Parameters, []Reference{{"ref", "audio/wav"}})
			if (e == nil) != v.Accepted {
				t.Fatal("Source acceptance mismatch", e)
			}
			if !bytes.Equal(original, v.Parameters) {
				t.Fatal("changed caller fingerprint bytes")
			}
			if e != nil {
				return
			}
			want, _ := object(v.Output)
			got, _ := object(p.payload)
			wantRaw, _ := json.Marshal(want)
			gotRaw, _ := json.Marshal(got)
			if !bytes.Equal(wantRaw, gotRaw) {
				t.Fatal("typed payload differs", string(wantRaw), string(gotRaw))
			}
			snapshot, e := p.Snapshot()
			if e != nil {
				t.Fatal(e)
			}
			restored, e := RestorePrepared(snapshot)
			if e != nil || !bytes.Equal(p.payload, restored.payload) {
				t.Fatal("frozen snapshot changed", e)
			}
		})
	}
}
func TestPrepareReferenceAndModelBoundary(t *testing.T) {
	for _, v := range []struct {
		kind, model, prompt string
		refs                []Reference
	}{{"local_qwen_tts", Zonos, "x", []Reference{{"r", "audio/wav"}}}, {"local_qwen_tts", QwenSmall, " ", []Reference{{"r", "audio/wav"}}}, {"local_qwen_tts", QwenSmall, "x", nil}, {"local_qwen_tts", QwenSmall, "x", []Reference{{"r", "image/png"}}}, {"local_qwen_tts", QwenSmall, "x", []Reference{{"r", "audio/wav"}, {"b", "audio/wav"}}}} {
		if _, e := Prepare(v.kind, v.model, v.prompt, json.RawMessage(`{"reference_text":"reference"}`), v.refs); e == nil {
			t.Fatal("invalid boundary accepted")
		}
	}
}
