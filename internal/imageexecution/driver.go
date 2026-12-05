// Package imageexecution owns the native synchronous image-model use case.
// Protocol, shared result delivery and durable task facts have separate owners.
package imageexecution

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/imageprovider"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type References interface {
	Content(context.Context, string) (*os.File, protocol.Resource, error)
}
type Driver struct {
	Fallback   execution.Driver
	Catalog    catalog.Catalog
	References References
	Results    modeldelivery.Sink
	Transport  http.RoundTripper
}

func payload(r protocol.Execution) (json.RawMessage, error) {
	value := map[string]any{"kind": "image", "prompt": r.Prompt, "model_id": r.Model}
	for key, data := range r.Parameters {
		value[key] = data
	}
	if len(r.ResourceIDs) > 0 {
		if _, ok := value["reference_asset_ids"]; !ok {
			value["reference_asset_ids"] = r.ResourceIDs
		}
	}
	return json.Marshal(value)
}
func (d *Driver) Validate(r protocol.Execution, c catalog.Connection) error {
	if c.Kind != imageprovider.Kind {
		if d.Fallback == nil {
			return fault.New(503, "model_driver_unavailable", "模型执行器未配置")
		}
		return d.Fallback.Validate(r, c)
	}
	if r.Kind != "model" || r.Capability != "image_generation" || len(r.Tools) != 0 {
		return fault.New(422, "unsupported_execution", "图像模型不支持此执行方式")
	}
	if d.References == nil || d.Results == nil || d.Transport == nil {
		return fault.New(503, "image_runtime_unavailable", "图像执行与结果端口未配置")
	}
	if _, err := catalog.NormalizeURL(c.BaseURL); err != nil {
		return err
	}
	raw, err := payload(r)
	if err != nil {
		return fault.New(422, "invalid_image_input", "图像参数无效")
	}
	if _, err = imageprovider.Prepare(r.Model, raw); err != nil {
		return fault.New(422, "invalid_image_input", "图像尺寸、提示词或引用不符合所选模型")
	}
	return nil
}
func (d *Driver) ValidateContext(ctx context.Context, r protocol.Execution, c catalog.Connection) error {
	if c.Kind != imageprovider.Kind {
		if validator, ok := d.Fallback.(execution.ContextValidator); ok {
			return validator.ValidateContext(ctx, r, c)
		}
		return d.Validate(r, c)
	}
	if err := d.Validate(r, c); err != nil {
		return err
	}
	raw, err := payload(r)
	if err != nil {
		return err
	}
	prepared, err := imageprovider.Prepare(r.Model, raw)
	if err != nil {
		return err
	}
	if _, err = d.references(ctx, r, prepared, func(ctx context.Context) error { return ctx.Err() }); err != nil {
		return fault.New(422, "invalid_reference", "参考图像不可用或不属于当前应用")
	}
	return nil
}
func (d *Driver) Execute(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit) (json.RawMessage, error) {
	if c.Kind != imageprovider.Kind && d.Fallback != nil {
		return d.Fallback.Execute(ctx, r, c, emit)
	}
	return nil, known("model_observer_required", "图像执行需要原任务持久观察端口")
}
func (d *Driver) ExecuteObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit, observe modeldelivery.Observer) (json.RawMessage, error) {
	if c.Kind != imageprovider.Kind {
		if driver, ok := d.Fallback.(execution.ObservedDriver); ok {
			return driver.ExecuteObserved(ctx, r, c, emit, observe)
		}
		return d.Execute(ctx, r, c, emit)
	}
	if err := d.Validate(r, c); err != nil {
		return nil, known("invalid_image_input", "图像参数或执行端口不可用")
	}
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok || authority.IsRecovery() || observe == nil {
		return nil, known("model_authority_required", "缺少原图像模型领取授权")
	}
	if err := authority.Check(ctx); err != nil {
		return nil, known("model_authorization_unavailable", "原任务授权已失效，未发出请求")
	}
	raw, err := payload(r)
	if err != nil {
		return nil, known("invalid_image_input", "图像输入无法冻结")
	}
	prepared, err := imageprovider.Prepare(r.Model, raw)
	if err != nil {
		return nil, known("invalid_image_input", "图像输入无法冻结")
	}
	snapshot, err := prepared.Snapshot()
	if err != nil {
		return nil, known("invalid_image_input", "图像输入无法冻结")
	}
	if err = save(observe, "image_prepared", snapshot, false); err != nil {
		return nil, unknown("model_observation_unconfirmed", "原图像参数尚未确认保存，没有继续操作")
	}
	refs, err := d.references(ctx, r, prepared, authority.Check)
	if err != nil {
		return nil, known("invalid_reference", "图像引用无效，未发出请求")
	}
	scope := modeldelivery.Scope{TaskID: authority.TaskID(), ApplicationID: r.ApplicationID, Authorize: authority.Check, Observe: observe}
	bound, err := scope.Bind(ctx, d.Results)
	if err != nil {
		return nil, known("image_staging_unavailable", "图像结果暂存无法核验，未发出请求")
	}
	client, err := imageprovider.NewClient(c.BaseURL, d.Transport)
	if err != nil {
		return nil, known("invalid_connection", "图像连接不可用")
	}
	client = client.WithInlineSink(bound)
	access := imageprovider.Access{Authorize: authority.Check, ResolveCredential: func(ctx context.Context) (string, error) {
		if err := authority.Check(ctx); err != nil {
			return "", err
		}
		return d.Catalog.Secret(ctx, c.CredentialRef)
	}}
	if err = save(observe, "image_submitting", json.RawMessage(`{"issued":true}`), false); err != nil {
		return nil, unknown("model_observation_unconfirmed", "图像发出栅栏未确认，没有发出请求")
	}
	observation, submitErr := client.Submit(ctx, access, prepared, refs)
	facts, err := saveImageObservation(observe, observation)
	if err != nil {
		return nil, unknown("model_observation_unconfirmed", "图像正向观察保留，尚未确认交付")
	}
	// A completely read supplier rejection remains a real final fact even if
	// the submitting browser was revoked after the response arrived.
	if facts.State == "failed" {
		return nil, known("generation_rejected", "供应商已明确拒绝图像生成请求")
	}
	if submitErr != nil {
		var problem *imageprovider.Fault
		if errors.As(submitErr, &problem) && !problem.Attempted {
			return nil, known(problem.Code, "图像请求未发出")
		}
		return nil, unknown("image_result_unconfirmed", "图像供应商结果未确认，不会重新提交")
	}
	return d.deliver(ctx, scope, facts)
}

func (d *Driver) references(ctx context.Context, r protocol.Execution, prepared imageprovider.Prepared, authorize func(context.Context) error) ([]imageprovider.Reference, error) {
	refs := make([]imageprovider.Reference, 0, len(prepared.References()))
	for _, slot := range prepared.References() {
		if err := authorize(ctx); err != nil {
			return nil, err
		}
		file, info, err := d.References.Content(ctx, slot.ID)
		if err != nil {
			return nil, err
		}
		if err = file.Close(); err != nil {
			return nil, err
		}
		if info.ID != slot.ID || info.ApplicationID != r.ApplicationID && info.ApplicationID != "core" {
			return nil, fault.New(403, "resource_scope", "此应用未持有参考素材")
		}
		ref, err := imageprovider.NewReference(slot, info.MIMEType, info.ByteSize, info.SHA256, func(ctx context.Context) (io.ReadCloser, error) {
			if err := authorize(ctx); err != nil {
				return nil, err
			}
			current, actual, err := d.References.Content(ctx, slot.ID)
			if err != nil {
				return nil, err
			}
			if actual != info {
				current.Close()
				return nil, fault.New(409, "reference_changed", "原参考素材已变化")
			}
			if err = authorize(ctx); err != nil {
				current.Close()
				return nil, err
			}
			return current, nil
		})
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}
func known(code, message string) error { return &execution.OutcomeError{Code: code, Message: message} }
func unknown(code, message string) error {
	return &execution.OutcomeError{Code: code, Message: message, Uncertain: true}
}
