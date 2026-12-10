package catalog

import (
	"context"
	"encoding/json"
	"testing"
)

func TestStandardVideoModelParametersDoNotDependOnRetiredProvider(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	doc := Document{Providers: []Provider{{ID: "gateway", Name: "Any standard gateway", Kind: "openai", Enabled: true, Models: []Model{{ID: "u06", Slug: "U06-9图3音频-V5", Enabled: true, Capabilities: []string{"video_generation"}}, {ID: "u17", Slug: "U17-9图1视频3音频V1-api", Enabled: true, Capabilities: []string{"video_generation"}}, {ID: "unknown", Slug: "unknown-standard-model", Enabled: true, Capabilities: []string{"video_generation"}}}}}}
	if _, err := c.Save(ctx, doc, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	opts, err := c.GenerationOptions(ctx)
	if err != nil || len(opts.Models) != 3 {
		t.Fatal(opts, err)
	}
	for i, want := range []int{0, 1} {
		row := opts.Models[i]
		var caps struct {
			Limits map[string]int `json:"reference_limits"`
		}
		if len(row.ParameterFields) == 0 || json.Unmarshal(row.VideoCapabilities, &caps) != nil || caps.Limits["image"] != 9 || caps.Limits["audio"] != 3 || caps.Limits["video"] != want || row.ProviderKind != "openai" || row.MaxReferenceImages != 9 {
			t.Fatal(row, string(row.VideoCapabilities))
		}
	}
	if len(opts.Models[2].WorkflowCapabilities) > 0 {
		t.Fatal("invented unknown model parameters")
	}
}
