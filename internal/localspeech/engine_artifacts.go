package localspeech

import "encoding/json"

// EngineArtifact is pinned bundled code metadata, not installed-environment or
// execution proof. A caller must still bind and verify the actual owned file.
type EngineArtifact struct {
	Relative string
	Size     int64
	SHA256   string
}

func EngineArtifacts() ([]EngineArtifact, error) {
	var source sourceManifest
	if json.Unmarshal(pinnedSource, &source) != nil {
		return nil, problem("runtime_manifest_invalid")
	}
	result := make([]EngineArtifact, 0, len(source.Files))
	for _, f := range source.Files {
		if f.Output == "" || f.Size <= 0 || !validSHA(f.SHA256) {
			return nil, problem("runtime_manifest_invalid")
		}
		result = append(result, EngineArtifact{f.Output, f.Size, f.SHA256})
	}
	if len(result) == 0 {
		return nil, problem("runtime_manifest_invalid")
	}
	return result, nil
}
