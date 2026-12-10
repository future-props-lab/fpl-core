package generationcatalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPinnedModelHubParametersCoverVideoCatalogWithoutExampleMaterials(t *testing.T) {
	var document struct {
		SHA    string `json:"sha256"`
		Models map[string]any
	}
	if json.Unmarshal(modelHubDeclarations, &document) != nil || len(document.Models) != 28 || len(document.SHA) != 64 {
		t.Fatal("incomplete provider declarations")
	}
	for slug := range document.Models {
		if slug == "indextts2-v1" {
			fields, ok, err := StandardSpeechFields(slug)
			if err != nil || !ok || !strings.Contains(string(fields), "emo_control_method") {
				t.Fatal(fields, ok, err)
			}
			continue
		}
		row, ok, err := StandardVideoTemplate(slug)
		if err != nil || !ok || len(row.ParameterFields) == 0 {
			t.Fatal(slug, err)
		}
		var fields map[string]map[string]any
		json.Unmarshal(row.ParameterFields, &fields)
		if fields["seed"]["default"] != nil {
			t.Fatal("example seed exposed", slug)
		}
		for _, bad := range []string{"default_local_path:", "https://", "api_key", "blank.png", "blank.wav"} {
			if strings.Contains(string(row.ParameterFields), bad) {
				t.Fatal("private/example material leaked", slug)
			}
		}
	}
	a, _, _ := StandardVideoTemplate("minimax_h3_804")
	if !strings.Contains(string(a.ParameterFields), "style_preset") {
		t.Fatal("dedicated model parameter missing")
	}
	b, _, _ := StandardVideoTemplate("minimax_h3_801")
	if !strings.Contains(string(b.ParameterFields), "workflow_mode") {
		t.Fatal("workflow quality mode confused with workshop input layout")
	}
}

func TestWorldLineVideoModesAndFormatsMatchDeclaredInputSlots(t *testing.T) {
	for _, tc := range []struct {
		model  string
		modes  string
		prompt bool
	}{
		{"minimax_h3_lightx2v", "frames", true},
		{"minimax_h3_b99_002", "frames", true},
		{"minimax_h3_z0901", "text", true},
		{"minimax_h3_803", "reference,text", true},
		{"minimax_h3_801", "reference", true},
		{"wan2.2animate-v4-motion_retargeting", "reference", false},
		{"minimax_h3_image_audio_to_video", "reference", false},
	} {
		row, ok, err := StandardVideoTemplate(tc.model)
		var caps struct {
			Modes   []string            `json:"supported_modes"`
			Prompt  bool                `json:"supports_prompt"`
			Formats map[string][]string `json:"reference_mime_types"`
		}
		if err != nil || !ok || json.Unmarshal(row.VideoCapabilities, &caps) != nil ||
			strings.Join(caps.Modes, ",") != tc.modes || caps.Prompt != tc.prompt {
			t.Fatal(tc.model, string(row.VideoCapabilities), err)
		}
		if row.MaxReferenceImages > 0 && len(caps.Formats["image"]) == 0 {
			t.Fatalf("%s is missing reference image MIME types", tc.model)
		}
	}
}
