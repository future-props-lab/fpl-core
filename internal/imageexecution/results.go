package imageexecution

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/imageprovider"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type imageFacts struct {
	State    string                        `json:"state"`
	URL      string                        `json:"result_url"`
	Selected *providerresult.InlineSummary `json:"inline_result,omitempty"`
	inline   *providerresult.InlineResult
}

func save(observe modeldelivery.Observer, stage string, raw json.RawMessage, query bool) error {
	value, err := json.Marshal(struct {
		Version int             `json:"version"`
		Stage   string          `json:"stage"`
		Facts   json.RawMessage `json:"facts"`
	}{1, stage, raw})
	if err != nil {
		return err
	}
	return observe(taskstore.ModelObservation{Private: value, QueryEvidence: query})
}
func saveImageObservation(observe modeldelivery.Observer, observation imageprovider.Observation) (imageFacts, error) {
	raw, err := observation.PrivateJSON()
	if err != nil {
		return imageFacts{}, err
	}
	var facts imageFacts
	if err = json.Unmarshal(raw, &facts); err != nil {
		return facts, err
	}
	if result, ok := observation.InlineResult(); ok {
		facts.inline = &result
	}
	return facts, save(observe, "image_submit", raw, observation.HasResultURL())
}
func resourceResult(resource protocol.Resource) (json.RawMessage, error) {
	return json.Marshal(struct {
		Resources []protocol.Resource `json:"resources"`
	}{[]protocol.Resource{resource}})
}
func (d *Driver) deliver(ctx context.Context, scope modeldelivery.Scope, facts imageFacts) (json.RawMessage, error) {
	if facts.State == "failed" {
		return nil, known("generation_rejected", "供应商已明确拒绝图像生成请求")
	}
	if facts.State != "completed" {
		return nil, unknown("image_result_unconfirmed", "没有已确认的原图像结果，不能重新提交")
	}
	original := modeldelivery.Original{URL: facts.URL}
	if facts.inline != nil {
		original.Inline = facts.inline
	} else {
		original.Selected = facts.Selected
	}
	resource, err := scope.Deliver(ctx, d.Results, original)
	if err != nil {
		return nil, unknown("result_materialization_unconfirmed", "图像原件和观察保留，本地资源交付尚未确认")
	}
	return resourceResult(resource)
}
