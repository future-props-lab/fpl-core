// Package videoexecution coordinates a single owned video-model attempt. Wire
// protocols, durable task facts and artifact publication keep separate owners.
package videoexecution

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

type References interface {
	Content(context.Context, string) (*os.File, protocol.Resource, error)
}
type ResultSink interface {
	Materialize(context.Context, string, string, string, func(context.Context) error, func(taskstore.ModelObservation) error) (protocol.Resource, error)
}
type TemporaryUploader interface {
	Upload(context.Context, videoprovider.ReferenceSlot, []byte, string, func(context.Context) error, func(taskstore.ModelObservation) error) (string, error)
}

type Driver struct {
	Fallback     execution.Driver
	Catalog      catalog.Catalog
	References   References
	Results      ResultSink
	Temporary    TemporaryUploader
	Transport    http.RoundTripper
	PollInterval time.Duration
}

func isVideo(c catalog.Connection) bool {
	return c.Kind == videoprovider.AutoDL || c.Kind == videoprovider.Zealman
}
func payload(r protocol.Execution) (json.RawMessage, error) {
	data := map[string]any{"prompt": r.Prompt, "kind": "video", "model_id": r.Model}
	for key, value := range r.Parameters {
		data[key] = value
	}
	if len(r.ResourceIDs) > 0 {
		if _, ok := data["reference_asset_ids"]; !ok {
			data["reference_asset_ids"] = r.ResourceIDs
		}
	}
	return json.Marshal(data)
}

func (d *Driver) Validate(r protocol.Execution, c catalog.Connection) error {
	if !isVideo(c) {
		if d.Fallback == nil {
			return fault.New(503, "model_driver_unavailable", "模型执行器未配置")
		}
		return d.Fallback.Validate(r, c)
	}
	if r.Kind != "model" || r.Capability != "video_generation" || len(r.Tools) != 0 {
		return fault.New(422, "unsupported_execution", "视频模型不支持此执行方式")
	}
	if d.Results == nil || d.References == nil || d.Transport == nil {
		return fault.New(503, "video_runtime_unavailable", "视频执行端口未配置")
	}
	if _, err := catalog.NormalizeURL(c.BaseURL); err != nil {
		return err
	}
	raw, err := payload(r)
	if err != nil {
		return fault.New(422, "invalid_video_input", "视频输入无效")
	}
	seed := uint64(1)
	prepared, err := videoprovider.Prepare(c.Kind, r.Model, raw, videoprovider.Defaults{Seed: &seed, ClientID: "fpl-validation"})
	if err != nil {
		return fault.New(422, "invalid_video_input", "视频工作流输入不符合所选模型")
	}
	if prepared.UsesTemporaryURLs() && d.Temporary == nil {
		return fault.New(503, "upload_unconfigured", "请配置临时素材上传服务")
	}
	return nil
}

// ValidateContext checks references outside the broker admission lock, matching
// original pre-admission ownership checks. Execution reopens/rechecks each one.
func (d *Driver) ValidateContext(ctx context.Context, r protocol.Execution, c catalog.Connection) error {
	if !isVideo(c) {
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
	seed := uint64(1)
	prepared, err := videoprovider.Prepare(c.Kind, r.Model, raw, videoprovider.Defaults{Seed: &seed, ClientID: "fpl-validation"})
	if err != nil {
		return err
	}
	if prepared.UsesTemporaryURLs() {
		if configurable, ok := d.Temporary.(interface{ Configured(context.Context) error }); ok {
			if err := configurable.Configured(ctx); err != nil {
				return fault.New(503, "upload_unconfigured", "请配置合法的临时素材上传服务")
			}
		}
	}
	_, err = d.references(ctx, r, prepared, func(ctx context.Context) error { return ctx.Err() })
	if err != nil {
		return fault.New(422, "invalid_reference", "参考素材不可用或不属于当前应用")
	}
	return nil
}

func (d *Driver) Execute(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit) (json.RawMessage, error) {
	if !isVideo(c) && d.Fallback != nil {
		return d.Fallback.Execute(ctx, r, c, emit)
	}
	return nil, &execution.OutcomeError{Code: "model_observer_required", Message: "视频执行需要原任务的持久观察端口"}
}

func (d *Driver) ExecuteObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if !isVideo(c) {
		if driver, ok := d.Fallback.(execution.ObservedDriver); ok {
			return driver.ExecuteObserved(ctx, r, c, emit, observe)
		}
		return d.Execute(ctx, r, c, emit)
	}
	if err := d.Validate(r, c); err != nil {
		return nil, known("invalid_video_input", "视频输入或执行端口不可用")
	}
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok || observe == nil || authority.IsRecovery() {
		return nil, known("model_authority_required", "缺少原模型领取与观察端口")
	}
	if err := authority.Check(ctx); err != nil {
		return nil, known("model_authorization_unavailable", "原任务授权已失效，未提交请求")
	}
	prepared, err := prepare(r, c.Kind)
	if err != nil {
		return nil, known("invalid_video_input", "视频参数无法冻结")
	}
	snapshot, err := prepared.Snapshot()
	if err != nil {
		return nil, known("invalid_video_input", "视频参数无法冻结")
	}
	if err = save(observe, "prepared", snapshot); err != nil {
		return nil, unknown("model_observation_unconfirmed", "视频参数未确认保存，没有继续操作")
	}
	client, err := videoprovider.NewClient(c.Kind, c.BaseURL, d.Transport)
	if err != nil {
		return nil, known("invalid_connection", "视频连接不可用")
	}
	client, err = d.bindInline(ctx, client, r.ApplicationID, authority, observe)
	if err != nil {
		return nil, known("video_staging_unavailable", "视频结果暂存无法核验，未发出生成请求")
	}
	access := videoprovider.Access{Authorize: authority.Check, ResolveCredential: func(ctx context.Context) (string, error) {
		if err := authority.Check(ctx); err != nil {
			return "", err
		}
		return d.Catalog.Secret(ctx, c.CredentialRef)
	}}
	refs, err := d.references(ctx, r, prepared, authority.Check)
	if err != nil {
		return nil, known("invalid_reference", "参考素材不可用或不属于当前应用")
	}
	values := make([]videoprovider.ReferenceValue, 0, len(refs))
	for _, reference := range refs {
		value := ""
		if c.Kind == videoprovider.Zealman {
			name := "fpl-" + strings.ReplaceAll(uuid.NewString(), "-", "") + reference.extension
			observation, uploadErr := client.Upload(ctx, access, videoprovider.ReferenceStream{Slot: reference.slot, MIME: reference.info.MIMEType, Name: name, Size: int64(len(reference.data)), Open: func(ctx context.Context) (io.ReadCloser, error) {
				if err := authority.Check(ctx); err != nil {
					return nil, err
				}
				return io.NopCloser(bytes.NewReader(reference.data)), nil
			}})
			facts, saveErr := saveProvider(observe, "upload", observation)
			if saveErr != nil {
				return nil, unknown("model_observation_unconfirmed", "上传观察尚未确认保存，没有继续提交")
			}
			if uploadErr != nil {
				return nil, known("reference_upload_unconfirmed", "参考素材上传未确认，生成请求没有发出；已有观察保留")
			}
			value = facts.UploadName
		} else if prepared.UsesTemporaryURLs() {
			value, err = d.Temporary.Upload(ctx, reference.slot, reference.data, reference.info.MIMEType, authority.Check, observe)
			if err != nil {
				return nil, known("temporary_upload_unconfirmed", "临时素材上传未确认，没有提交生成请求；已有观察保留")
			}
		} else {
			value = "data:" + reference.info.MIMEType + ";base64," + base64.StdEncoding.EncodeToString(reference.data)
		}
		values = append(values, videoprovider.NewReferenceValue(reference.slot, reference.info.MIMEType, int64(len(reference.data)), value))
	}
	// The broker's issue CAS and this durable fence precede the sole paid POST.
	if err = save(observe, "submitting", json.RawMessage(`{"issued":true}`)); err != nil {
		return nil, unknown("model_observation_unconfirmed", "发出栅栏未确认，没有提交请求")
	}
	observation, submitErr := client.Submit(ctx, access, prepared, values)
	facts, err := saveProvider(observe, "submit", observation)
	if err != nil {
		return nil, unknown("model_observation_unconfirmed", "提交观察尚未确认保存，请核对原任务")
	}
	if submitErr != nil {
		return nil, classify(submitErr)
	}
	return d.follow(ctx, r, client, access, facts, authority, observe)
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

func prepare(r protocol.Execution, kind string) (videoprovider.Prepared, error) {
	raw, err := payload(r)
	if err != nil {
		return videoprovider.Prepared{}, err
	}
	// Source workflows choose a random seed once. The private normalized snapshot
	// is saved before any upload or submission and never regenerated on recovery.
	defaults := videoprovider.Defaults{}
	if kind == videoprovider.Zealman {
		id, err := uuid.NewRandom()
		if err != nil {
			return videoprovider.Prepared{}, err
		}
		defaults.ClientID = "fpl-" + strings.ReplaceAll(id.String(), "-", "")
	}
	prepared, err := videoprovider.Prepare(kind, r.Model, raw, defaults)
	if err == nil {
		return prepared, nil
	}
	var problem *videoprovider.Fault
	if !errors.As(err, &problem) || problem.Code != "seed_required" {
		return videoprovider.Prepared{}, err
	}
	minimum, maximum, required, err := videoprovider.DefaultSeedRange(kind, r.Model)
	if err != nil {
		return videoprovider.Prepared{}, err
	}
	if !required {
		return videoprovider.Prepared{}, fmt.Errorf("unexpected workflow seed requirement")
	}
	n, err := rand.Int(rand.Reader, new(big.Int).SetUint64(maximum-minimum+1))
	if err != nil {
		return videoprovider.Prepared{}, err
	}
	seed := n.Uint64() + minimum
	defaults.Seed = &seed
	return videoprovider.Prepare(kind, r.Model, raw, defaults)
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
func save(observe func(taskstore.ModelObservation) error, stage string, raw json.RawMessage) error {
	value, err := json.Marshal(struct {
		Version int             `json:"version"`
		Stage   string          `json:"stage"`
		Facts   json.RawMessage `json:"facts"`
	}{1, stage, raw})
	if err != nil {
		return err
	}
	return observe(taskstore.ModelObservation{Private: value})
}
func known(code, message string) error { return &execution.OutcomeError{Code: code, Message: message} }
func unknown(code, message string) error {
	return &execution.OutcomeError{Code: code, Message: message, Uncertain: true}
}
func classify(err error) error {
	var problem *videoprovider.Fault
	if errors.As(err, &problem) && !problem.Uncertain {
		return known(problem.Code, "视频供应商请求被拒绝或未发出")
	}
	return unknown("video_result_unconfirmed", "视频供应商结果未确认，请核对原任务；不会自动重提")
}
