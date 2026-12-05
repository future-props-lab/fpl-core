package localspeech

import "testing"

func TestEngineArtifactsAreIndependentPinnedMetadata(t *testing.T) {
	a, e := EngineArtifacts()
	if e != nil || len(a) != 5 {
		t.Fatal("engine metadata missing")
	}
	prior := a[0]
	a[0].SHA256 = "changed"
	b, e := EngineArtifacts()
	if e != nil || b[0] != prior {
		t.Fatal("caller changed embedded evidence")
	}
	seen := map[string]bool{}
	for _, f := range b {
		seen[f.Relative] = true
	}
	for _, name := range []string{"qwen/worker.py", "qwen/requirements.txt", "zonos/worker.py", "zonos/requirements.txt", "manifest.json"} {
		if !seen[name] {
			t.Fatal("incomplete engine metadata")
		}
	}
}
