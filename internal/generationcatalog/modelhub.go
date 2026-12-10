package generationcatalog

import (
	_ "embed"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Public, pinned adapter declarations only. Never read a gateway database or
// import runtime settings/default example media into a user's request.
//
//go:embed modelhub_parameters.json
var modelHubDeclarations []byte

func modelHubTemplate(slug string) (protocol.GenerationOption, bool, error) {
	var document struct {
		Models map[string]struct {
			Kind           string              `json:"kind"`
			Fields         json.RawMessage     `json:"fields"`
			Limits         map[string]int      `json:"reference_limits"`
			Minimums       map[string]int      `json:"reference_minimums"`
			Modes          []string            `json:"supported_modes"`
			Formats        map[string][]string `json:"reference_mime_types"`
			MaxBytes       int64               `json:"max_reference_bytes"`
			PromptRequired bool                `json:"prompt_required"`
		}
	}
	if err := json.Unmarshal(modelHubDeclarations, &document); err != nil {
		return protocol.GenerationOption{}, false, err
	}
	spec, ok := document.Models[slug]
	if !ok || spec.Kind != "video" {
		return protocol.GenerationOption{}, false, nil
	}
	// Native/legacy controls receive the confirmed media rules; richer controls
	// use parameter_fields, including enums and optional workflow-only switches.
	capabilities := map[string]any{"reference_limits": spec.Limits, "reference_minimums": spec.Minimums, "supported_modes": spec.Modes, "reference_mime_types": spec.Formats, "resolutions": []string{}, "ratios": []string{}, "supports_duration": false, "supports_ratio": false, "supports_watermark": false, "supports_generate_audio": false, "supports_prompt": spec.PromptRequired, "prompt_required": spec.PromptRequired, "max_prompt_length": 20000, "reference_video_upload_configured": true}
	if spec.MaxBytes > 0 {
		capabilities["max_reference_bytes"] = spec.MaxBytes
	}
	caps, _ := json.Marshal(capabilities)
	return protocol.GenerationOption{Kind: "video", Sizes: []string{}, MaxReferenceImages: spec.Limits["image"], ParameterFields: spec.Fields, VideoCapabilities: caps}, true, nil
}

// Speech extensions are offered separately so image/video DTO consumers retain
// their original kind union. Reference audio is configured at the provider.
func StandardSpeechFields(slug string) (json.RawMessage, bool, error) {
	var document struct {
		Models map[string]struct {
			Kind   string
			Fields json.RawMessage
		}
	}
	if err := json.Unmarshal(modelHubDeclarations, &document); err != nil {
		return nil, false, err
	}
	row, ok := document.Models[slug]
	return row.Fields, ok && row.Kind == "speech_synthesis", nil
}
