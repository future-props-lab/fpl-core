package execution

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestModelHubDedicatedParametersAreValidatedAndFlattenedBeforeDispatch(t *testing.T) {
	input := protocol.Execution{Model: "minimax_h3_801", Parameters: map[string]any{"mode": "reference", "model_parameters": map[string]any{"duration": 6, "resolution": "768p竖(768*1376)", "workflow_mode": "高质模式", "seed": 42}}}
	body, _, err := standardVideoInput(input)
	if err != nil || body["mode"] != "高质模式" || body["duration"] != json.Number("6") || body["seconds"] != nil || body["model_parameters"] != nil {
		t.Fatal(body, err)
	}
	input.Parameters["model_parameters"].(map[string]any)["resolution"] = "720p"
	if _, _, err = standardVideoInput(input); err == nil || !strings.Contains(err.Error(), "resolution") {
		t.Fatal(err)
	}
	input.Parameters["model_parameters"] = map[string]any{"width": 1024}
	if _, _, err = standardVideoInput(input); err == nil || !strings.Contains(err.Error(), "width") {
		t.Fatal(err)
	}
}
func TestModelHubReferencesAreValidatedAgainstActualWorkflowNotGenericLimits(t *testing.T) {
	input := protocol.Execution{Model: "minimax_h3_lightx2v_no_pic", Prompt: "移动镜头", Parameters: map[string]any{}}
	if err := validateStandardVideoModel(input, map[string]int{"image": 1}, 4); err == nil {
		t.Fatal("text-only workflow accepted an image")
	}
	if err := validateStandardVideoModel(input, map[string]int{}, 0); err != nil {
		t.Fatal(err)
	}
}

func TestModelHubOptionalParametersAreOmittedAndSuppliedWorkflowValuesValidated(t *testing.T) {
	for _, model := range []string{"U06-9图3音频-V5", "U17-9图1视频3音频V1-api", "minimax_h3_801"} {
		input := protocol.Execution{Model: model, Parameters: map[string]any{"duration": 5}}
		if _, _, err := standardVideoInput(input); err != nil {
			t.Fatal(model, err)
		}
	}
	input := protocol.Execution{Model: "U06-9图3音频-V5", Parameters: map[string]any{"duration": 5, "workflow_parameters": map[string]any{"width": nil, "height": "", "seed": nil}}}
	body, _, err := standardVideoInput(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"width", "height", "seed"} {
		if _, exists := body[key]; exists {
			t.Fatal("blank optional parameter transmitted", key)
		}
	}
	for _, tc := range []struct {
		model, key string
		value      any
		valid      bool
	}{
		{"U06-9图3音频-V5", "width", 1030, true},
		{"U06-9图3音频-V5", "height", 128, true},
		{"U06-9图3音频-V5", "seed", 1.5, false},
		{"U17-9图1视频3音频V1-api", "megapixels", 1.05, true},
		{"U17-9图1视频3音频V1-api", "upscale_factor", 3, true},
		{"U17-9图1视频3音频V1-api", "width", 1344, false},
		{"U06-9图3音频-V5", "megapixels", 0.9, false},
	} {
		input.Model = tc.model
		input.Parameters["workflow_parameters"] = map[string]any{tc.key: tc.value}
		if _, _, err := standardVideoInput(input); (err == nil) != tc.valid {
			t.Fatal("parameter validation differs from gateway", tc, err)
		}
	}
	input.Model = "U17-9图1视频3音频V1-api"
	input.Parameters = map[string]any{"duration": 5, "ratio": "2:7"}
	if _, _, err := standardVideoInput(input); err == nil {
		t.Fatal("invalid supplied ratio accepted")
	}
}

func TestWorldLineFrameOrderAndDurationAlias(t *testing.T) {
	input := protocol.Execution{Model: "minimax_h3_lightx2v", Prompt: "镜头推进", ResourceIDs: []string{"end", "start"},
		Parameters: map[string]any{"seconds": 6, "first_frame_asset_id": "start", "last_frame_asset_id": "end"}}
	body, files, err := standardVideoInput(input)
	if err != nil || body["duration"] != 6 || body["seconds"] != nil || len(files) != 2 ||
		files[0] != (videoInputFile{"start", "image[]"}) || files[1] != (videoInputFile{"end", "image[]"}) {
		t.Fatal(body, files, err)
	}
	input.Parameters["duration"] = 7
	if _, _, err := standardVideoInput(input); err == nil {
		t.Fatal("accepted conflicting durations")
	}
}

func TestWorldLineRequiredInputsAndExactSeed(t *testing.T) {
	input := protocol.Execution{Model: "minimax_h3_804", Parameters: map[string]any{"model_parameters": map[string]any{"seed": json.Number("9007199254740993")}}}
	body, _, err := standardVideoInput(input)
	if err != nil || body["seed"] != json.Number("9007199254740993") {
		t.Fatal(body, err)
	}
	if err := validateStandardVideoModel(input, nil, 0); err == nil {
		t.Fatal("missing H3 prompt")
	}
	input.Model = "wan2.2animate-v4-motion_retargeting"
	input.Parameters = nil
	counts := map[string]int{"image": 1, "video": 1}
	if err := validateStandardVideoModel(input, counts, 0); err != nil {
		t.Fatal(err)
	}
	input.Parameters = map[string]any{"duration": 6}
	if err := validateStandardVideoModel(input, counts, 0); err == nil {
		t.Fatal("duration on a workflow without duration")
	}
	for _, slug := range []string{"U06-9图3音频-V5", "U17-9图1视频3音频V1-api"} {
		input.Model, input.Prompt = slug, "镜头推进"
		for _, duration := range []any{nil, 4.5, 16} {
			input.Parameters = map[string]any{"duration": duration}
			if err := validateStandardVideoModel(input, nil, 0); err == nil {
				t.Fatal(slug, duration)
			}
		}
		input.Parameters = map[string]any{"duration": 6}
		body, _, err := standardVideoInput(input)
		if err != nil || body["duration"] != 6 || body["seconds"] != nil {
			t.Fatal(slug, body, err)
		}
	}
}

func TestModelHubWireSeedDoesNotRoundToMaximum(t *testing.T) {
	r := protocol.Execution{Model: "minimax_h3_804"}
	for _, test := range []struct {
		seed  string
		valid bool
	}{{"9007199254740993", true}, {"100000000000000000", true}, {"100000000000000001", false}} {
		r.Parameters = map[string]any{"model_parameters": map[string]any{"seed": test.seed}}
		body, _, err := standardVideoInput(r)
		if (err == nil) != test.valid || test.valid && body["seed"] != json.Number(test.seed) {
			t.Fatal(test, body, err)
		}
	}
}
