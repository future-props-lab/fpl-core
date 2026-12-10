// Package modeldelivery shares result delivery mechanics. It owns no task,
// credential, provider protocol, schema, queue, activation or business state.
package modeldelivery

import (
	"context"
	"fmt"

	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Observer = func(taskstore.ModelObservation) error
type Authorizer = func(context.Context) error
type Sink interface {
	MaterializeMedia(context.Context, string, string, string, Authorizer, Observer) (protocol.Resource, error)
	BindInline(context.Context, string, string, Authorizer, Observer) (providerresult.InlineSink, error)
	MaterializeInline(context.Context, string, string, providerresult.InlineResult, Authorizer, Observer) (protocol.Resource, error)
	RecoverIfPresent(context.Context, string, string, Authorizer, Observer) (protocol.Resource, bool, error)
	RecoverSelectedInline(context.Context, string, string, providerresult.InlineSummary, Authorizer, Observer) (protocol.Resource, error)
}

// Scope is supplied by an already authenticated owned attempt or explicit
// recovery. It is not a serializable substitute for that authority.
type Scope struct {
	TaskID, ApplicationID string
	Authorize             Authorizer
	Observe               Observer
}

func (Scope) Format(s fmt.State, _ rune) { fmt.Fprint(s, "<private model delivery scope>") }
func (Scope) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("model delivery scope cannot be serialized")
}
func (s Scope) check(ctx context.Context) error {
	if s.TaskID == "" || s.ApplicationID == "" || s.Authorize == nil || s.Observe == nil {
		return fault.New(403, "model_delivery_authority_required", "模型结果交付缺少原任务授权与观察端口")
	}
	return s.Authorize(ctx)
}
func (s Scope) Bind(ctx context.Context, sink Sink) (providerresult.InlineSink, error) {
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	if sink == nil {
		return nil, fault.New(503, "model_delivery_unavailable", "结果交付端口未配置")
	}
	return sink.BindInline(ctx, s.TaskID, s.ApplicationID, s.Authorize, s.Observe)
}

// Original holds exactly one Source-selected result. An in-memory capability or
// a verified saved summary is never obtained from a client request payload.
type Original struct {
	URL      string
	Inline   *providerresult.InlineResult
	Selected *providerresult.InlineSummary
}

func (Original) Format(s fmt.State, _ rune) { fmt.Fprint(s, "<private model original>") }
func (Original) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("model original cannot be serialized")
}
func (s Scope) Deliver(ctx context.Context, sink Sink, original Original) (protocol.Resource, error) {
	if err := s.check(ctx); err != nil {
		return protocol.Resource{}, err
	}
	if sink == nil {
		return protocol.Resource{}, fault.New(503, "model_delivery_unavailable", "结果交付端口未配置")
	}
	count := 0
	if original.URL != "" {
		count++
	}
	if original.Inline != nil {
		count++
	}
	if original.Selected != nil {
		count++
	}
	if count != 1 {
		return protocol.Resource{}, fault.New(409, "model_result_conflict", "原供应商结果缺失或冲突，未选择其他结果")
	}
	if original.Inline != nil {
		return sink.MaterializeInline(ctx, s.TaskID, s.ApplicationID, *original.Inline, s.Authorize, s.Observe)
	}
	if original.Selected != nil {
		return sink.RecoverSelectedInline(ctx, s.TaskID, s.ApplicationID, *original.Selected, s.Authorize, s.Observe)
	}
	return sink.MaterializeMedia(ctx, s.TaskID, s.ApplicationID, original.URL, s.Authorize, s.Observe)
}
func (s Scope) Recover(ctx context.Context, sink Sink) (protocol.Resource, bool, error) {
	if err := s.check(ctx); err != nil {
		return protocol.Resource{}, true, err
	}
	if sink == nil {
		return protocol.Resource{}, true, fault.New(503, "model_delivery_unavailable", "结果交付端口未配置")
	}
	return sink.RecoverIfPresent(ctx, s.TaskID, s.ApplicationID, s.Authorize, s.Observe)
}
