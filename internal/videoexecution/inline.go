package videoexecution

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type inlineSink interface {
	BindInline(context.Context, string, string, func(context.Context) error, func(taskstore.ModelObservation) error) (videoprovider.InlineSink, error)
	MaterializeInline(context.Context, string, string, videoprovider.InlineResult, func(context.Context) error, func(taskstore.ModelObservation) error) (protocol.Resource, error)
}
type localRecovery interface {
	RecoverIfPresent(context.Context, string, string, func(context.Context) error, func(taskstore.ModelObservation) error) (protocol.Resource, bool, error)
}
type inlineRecovery interface {
	RecoverSelectedInline(context.Context, string, string, videoprovider.InlineSummary, func(context.Context) error, func(taskstore.ModelObservation) error) (protocol.Resource, error)
}

func (d *Driver) bindInline(ctx context.Context, client *videoprovider.Client, application string, authority execution.ModelAuthority, observe func(taskstore.ModelObservation) error) (*videoprovider.Client, error) {
	if sink, ok := d.Results.(modeldelivery.Sink); ok {
		bound, err := deliveryScope(application, authority, observe).Bind(ctx, sink)
		if err != nil {
			return nil, err
		}
		return client.WithInlineSink(bound), nil
	}
	if sink, ok := d.Results.(inlineSink); ok {
		bound, err := sink.BindInline(ctx, authority.TaskID(), application, authority.Check, observe)
		if err != nil {
			return nil, err
		}
		return client.WithInlineSink(bound), nil
	}
	return client, nil
}
func deliveryScope(application string, authority execution.ModelAuthority, observe func(taskstore.ModelObservation) error) modeldelivery.Scope {
	return modeldelivery.Scope{TaskID: authority.TaskID(), ApplicationID: application, Authorize: authority.Check, Observe: observe}
}
func resourceResult(resource protocol.Resource) (json.RawMessage, error) {
	return json.Marshal(struct {
		Resources []protocol.Resource `json:"resources"`
	}{[]protocol.Resource{resource}})
}

func (d *Driver) materializeInline(ctx context.Context, application string, facts providerFacts, authority execution.ModelAuthority, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if facts.State != "completed" {
		return nil, unknown("inline_result_unconfirmed", "内联候选未确认属于已完成的原供应商结果")
	}
	var resource protocol.Resource
	var err error
	if sink, ok := d.Results.(modeldelivery.Sink); ok {
		original := modeldelivery.Original{Inline: facts.inline}
		if facts.inline == nil {
			original.Selected = facts.InlineSummary
		}
		resource, err = deliveryScope(application, authority, observe).Deliver(ctx, sink, original)
		if err != nil {
			return nil, unknown("result_materialization_unconfirmed", "内联原件与观察保留，本地结果交付尚未确认")
		}
		return resourceResult(resource)
	}
	if facts.inline != nil {
		sink, ok := d.Results.(inlineSink)
		if !ok {
			return nil, unknown("inline_sink_unavailable", "内联结果暂存端口不可用")
		}
		resource, err = sink.MaterializeInline(ctx, authority.TaskID(), application, *facts.inline, authority.Check, observe)
	} else {
		sink, ok := d.Results.(inlineRecovery)
		if !ok || facts.InlineSummary == nil {
			return nil, unknown("inline_recovery_unavailable", "原内联结果尚未获得可核验恢复端口")
		}
		resource, err = sink.RecoverSelectedInline(ctx, authority.TaskID(), application, *facts.InlineSummary, authority.Check, observe)
	}
	if err != nil {
		return nil, unknown("result_materialization_unconfirmed", "内联原件与观察保留，本地结果交付尚未确认")
	}
	return resourceResult(resource)
}
