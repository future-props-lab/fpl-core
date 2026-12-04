package catalog

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestApplicationModelOptionsMatchPython(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	_, err := c.Save(ctx, Document{Providers: []Provider{{ID: "p-synthetic", Name: "Synthetic", Kind: "openai", Enabled: true, Models: []Model{{ID: "model-asr", ProviderID: "p-synthetic", Slug: "whisper-1", Label: "ASR", Description: "Synthetic fixture", Capabilities: []string{"speech_recognition"}, Enabled: true}}}}}, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile("testdata/python-options.json")
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(expected, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("public model options differ from Python\nGo: %s\nPython: %s", raw, expected)
	}
}
