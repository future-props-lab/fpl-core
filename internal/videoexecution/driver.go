// Package videoexecution retains query-only recovery for original private video jobs.
package videoexecution

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"time"
)

type ResultSink interface {
	Materialize(context.Context, string, string, string, func(context.Context) error, func(taskstore.ModelObservation) error) (protocol.Resource, error)
}
type Driver struct {
	Fallback     execution.Driver
	Catalog      catalog.Catalog
	Results      ResultSink
	Transport    http.RoundTripper
	PollInterval time.Duration
}

func isVideo(c catalog.Connection) bool {
	return c.Kind == videoprovider.AutoDL || c.Kind == videoprovider.Zealman
}
func (*Driver) Validate(protocol.Execution, catalog.Connection) error {
	return fault.New(410, "connection_retired", "原生视频主动入口已退役，请使用兼容服务")
}
func (d *Driver) ValidateContext(_ context.Context, r protocol.Execution, c catalog.Connection) error {
	return d.Validate(r, c)
}
func (*Driver) Execute(context.Context, protocol.Execution, catalog.Connection, execution.Emit) (json.RawMessage, error) {
	return nil, known("connection_retired", "原生视频主动入口已退役")
}
func (*Driver) ExecuteObserved(context.Context, protocol.Execution, catalog.Connection, execution.Emit, func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	return nil, known("connection_retired", "原生视频主动入口已退役")
}
func (d *Driver) follow(ctx context.Context, r protocol.Execution, client *videoprovider.Client, access videoprovider.Access, facts providerFacts, authority execution.ModelAuthority, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	interval := d.PollInterval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	for {
		if facts.State == "failed" {
			return nil, known("provider_failed", "供应商已确认生成失败")
		}
		if facts.inline != nil || facts.InlineSummary != nil {
			return d.materializeInline(ctx, r.ApplicationID, facts, authority, observe)
		}
		if facts.ResultURL != "" {
			if err := authority.Check(ctx); err != nil {
				return nil, unknown("model_authorization_unavailable", "已保留原结果观察；授权失效后未下载或发布")
			}
			var resource protocol.Resource
			var err error
			if sink, ok := d.Results.(modeldelivery.Sink); ok {
				resource, err = deliveryScope(r.ApplicationID, authority, observe).Deliver(ctx, sink, modeldelivery.Original{URL: facts.ResultURL})
			} else {
				resource, err = d.Results.Materialize(ctx, authority.TaskID(), r.ApplicationID, facts.ResultURL, authority.Check, observe)
			}
			if err != nil {
				return nil, unknown("result_materialization_unconfirmed", "供应商结果已保留，本地文件交付尚未确认")
			}
			return resourceResult(resource)
		}
		if facts.TaskID == "" {
			return nil, unknown("provider_task_unconfirmed", "供应商任务号未确认，不会重新提交")
		}
		observation, pollErr := client.Poll(ctx, access, facts.TaskID)
		next, err := saveProvider(observe, "poll", observation)
		if err != nil {
			return nil, unknown("model_observation_unconfirmed", "供应商观察尚未确认保存，没有继续查询")
		}
		facts = next
		if pollErr != nil {
			if facts.State == "failed" {
				return nil, known("provider_failed", "供应商已确认生成失败")
			}
			return nil, unknown("video_result_unconfirmed", "原供应商任务查询未确认；没有重新提交或推断失败")
		}
		if facts.State == "failed" || facts.ResultURL != "" || facts.inline != nil || facts.InlineSummary != nil {
			continue
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, unknown("remote_result_unconfirmed", "本地等待已停止，请核对原供应商结果")
		case <-timer.C:
		}
	}
}

type providerFacts struct {
	TaskID        string                       `json:"provider_task_id"`
	ResultURL     string                       `json:"result_url"`
	UploadName    string                       `json:"upload_name"`
	State         string                       `json:"state"`
	InlineSummary *videoprovider.InlineSummary `json:"inline_result,omitempty"`
	inline        *videoprovider.InlineResult
}

func saveProvider(observe func(taskstore.ModelObservation) error, stage string, observation videoprovider.Observation) (providerFacts, error) {
	raw, err := observation.PrivateJSON()
	if err != nil {
		return providerFacts{}, err
	}
	var facts providerFacts
	if err = json.Unmarshal(raw, &facts); err != nil {
		return facts, err
	}
	if result, ok := observation.InlineResult(); ok {
		facts.inline = &result
	}
	value, err := json.Marshal(struct {
		Version int             `json:"version"`
		Stage   string          `json:"stage"`
		Facts   json.RawMessage `json:"facts"`
	}{1, stage, raw})
	if err != nil {
		return facts, err
	}
	return facts, observe(taskstore.ModelObservation{Private: value, QueryEvidence: observation.HasTaskID() || observation.HasResultURL()})
}

func known(code, message string) error { return &execution.OutcomeError{Code: code, Message: message} }
func unknown(code, message string) error {
	return &execution.OutcomeError{Code: code, Message: message, Uncertain: true}
}
