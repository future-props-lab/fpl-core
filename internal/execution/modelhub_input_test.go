package execution

import (
	"github.com/future-props-lab/fpl-core/protocol"
	"strings"
	"testing"
)

func TestModelHubDedicatedParametersAreValidatedAndFlattenedBeforeDispatch(t *testing.T) {
	input := protocol.Execution{Model: "minimax_h3_801", Parameters: map[string]any{"mode": "reference", "model_parameters": map[string]any{"duration": 6, "resolution": "768p竖(768*1376)", "workflow_mode": "高质模式", "seed": 42}}}
	body, _, err := standardVideoInput(input)
	if err != nil || body["mode"] != "高质模式" || body["seconds"] != float64(6) || body["model_parameters"] != nil {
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
	input := protocol.Execution{Model: "minimax_h3_lightx2v_no_pic", Parameters: map[string]any{}}
	if err := validateStandardVideoModel(input, map[string]int{"image": 1}, 4); err == nil {
		t.Fatal("text-only workflow accepted an image")
	}
	if err := validateStandardVideoModel(input, map[string]int{}, 0); err != nil {
		t.Fatal(err)
	}
}
