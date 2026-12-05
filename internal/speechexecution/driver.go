// Package speechexecution owns the local speech model use case. The existing
// Broker owns tasks/authority; localspeech owns only the isolated engine, and
// videoresult retains/publishes originals through its existing transaction.
package speechexecution

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type References interface {
	Content(context.Context, string) (*os.File, protocol.Resource, error)
}
type LocalSink interface {
	BindLocalOriginal(context.Context, string, string, string, string, *os.File, videoresult.LocalExpected, modeldelivery.Authorizer, modeldelivery.Observer) (*videoresult.LocalOriginal, error)
	MaterializeLocal(context.Context, string, string, *videoresult.LocalOriginal, modeldelivery.Authorizer, modeldelivery.Observer) (protocol.Resource, error)
	RecoverIfPresent(context.Context, string, string, modeldelivery.Authorizer, modeldelivery.Observer) (protocol.Resource, bool, error)
}
type Driver struct {
	Fallback   execution.Driver
	References References
	Results    LocalSink
	Runtime    RuntimeProvider
	// Additional fresh checks around admission-time resource reads. The Broker
	// remains the admission authority; live attempts use only ModelAuthority.
	Authorize func(context.Context, string) error
}

func handles(c catalog.Connection) bool {
	return c.Kind == "local_qwen_tts" || c.Kind == "local_zonos_tts"
}
func unavailable() error {
	return fault.New(503, "speech_runtime_unavailable", "本地语音运行环境或原件端口尚未核验")
}
func known(code, message string) error { return &execution.OutcomeError{Code: code, Message: message} }
func unknown(code, message string) error {
	return &execution.OutcomeError{Code: code, Message: message, Uncertain: true}
}
func prepare(r protocol.Execution, c catalog.Connection, mime string) (localspeech.Prepared, error) {
	raw, e := json.Marshal(r.Parameters)
	if e != nil {
		return localspeech.Prepared{}, e
	}
	if string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	return localspeech.Prepare(c.Kind, r.Model, r.Prompt, raw, []localspeech.Reference{{ID: r.ResourceIDs[0], MIMEType: mime}})
}
func (d *Driver) Validate(r protocol.Execution, c catalog.Connection) error {
	if !handles(c) {
		if d.Fallback == nil {
			return unavailable()
		}
		return d.Fallback.Validate(r, c)
	}
	if r.Kind != "local" || r.Capability != "speech_synthesis" || len(r.ResourceIDs) != 1 || len(r.Tools) != 0 || c.BaseURL != "" || c.CredentialRef != "" {
		return fault.New(422, "unsupported_execution", "本地语音仅接受一个音频引用与明确的本地模型")
	}
	if d.References == nil || d.Results == nil || d.Runtime == nil || d.Authorize == nil {
		return unavailable()
	}
	if _, e := prepare(r, c, "audio/wav"); e != nil {
		return fault.New(422, "invalid_speech_input", "语音参数不符合所选本地模型")
	}
	return nil
}
func (d *Driver) runtime(ctx context.Context, model string) (Runtime, error) {
	runtime, e := d.Runtime.Resolve(ctx, model)
	if e != nil || runtime == nil || runtime.ModelID() != model || runtime.Check(ctx) != nil {
		return nil, unavailable()
	}
	root, e := d.Runtime.JobRoot(ctx, model)
	if e != nil || root != runtime.JobRoot() {
		return nil, unavailable()
	}
	canonical, e := privatefile.CheckRoot(root)
	if e != nil || canonical != root {
		return nil, unavailable()
	}
	return runtime, nil
}
func (d *Driver) ValidateContext(ctx context.Context, r protocol.Execution, c catalog.Connection) error {
	if !handles(c) {
		if v, ok := d.Fallback.(execution.ContextValidator); ok {
			return v.ValidateContext(ctx, r, c)
		}
		return d.Validate(r, c)
	}
	if e := d.Validate(r, c); e != nil {
		return e
	}
	auth := func(ctx context.Context) error { return d.Authorize(ctx, r.ApplicationID) }
	if e := auth(ctx); e != nil {
		return e
	}
	if _, e := d.runtime(ctx, r.Model); e != nil {
		return e
	}
	f, info, e := d.reference(ctx, r, auth)
	if e != nil {
		return fault.New(422, "invalid_reference", "参考音频不可用或不属于当前应用")
	}
	if e = f.Close(); e != nil {
		return fault.New(422, "invalid_reference", "参考音频读取未确认")
	}
	if _, e = prepare(r, c, info.MIMEType); e != nil {
		return fault.New(422, "invalid_speech_input", "语音参数不符合所选本地模型")
	}
	return auth(ctx)
}
func (d *Driver) reference(ctx context.Context, r protocol.Execution, auth modeldelivery.Authorizer) (*os.File, protocol.Resource, error) {
	if e := auth(ctx); e != nil {
		return nil, protocol.Resource{}, e
	}
	f, info, e := d.References.Content(ctx, r.ResourceIDs[0])
	if e != nil {
		if f != nil {
			f.Close()
		}
		return nil, info, e
	}
	if f == nil || info.ID != r.ResourceIDs[0] || info.ApplicationID != r.ApplicationID && info.ApplicationID != "core" || strings.SplitN(info.MIMEType, "/", 2)[0] != "audio" {
		if f != nil {
			f.Close()
		}
		return nil, info, fault.New(403, "resource_scope", "此应用未持有参考音频")
	}
	if e = auth(ctx); e != nil {
		f.Close()
		return nil, info, e
	}
	return f, info, nil
}
func (d *Driver) Execute(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit) (json.RawMessage, error) {
	if !handles(c) && d.Fallback != nil {
		return d.Fallback.Execute(ctx, r, c, emit)
	}
	return nil, known("model_observer_required", "本地语音需要原任务持久观察端口")
}
func (d *Driver) ExecuteObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, emit execution.Emit, observe modeldelivery.Observer) (json.RawMessage, error) {
	if !handles(c) {
		if v, ok := d.Fallback.(execution.ObservedDriver); ok {
			return v.ExecuteObserved(ctx, r, c, emit, observe)
		}
		return d.Execute(ctx, r, c, emit)
	}
	if e := d.Validate(r, c); e != nil {
		return nil, known("invalid_speech_input", "本地语音参数或执行端口不可用")
	}
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok || authority.IsRecovery() || observe == nil {
		return nil, known("model_authority_required", "缺少本地语音原任务领取授权")
	}
	if e := authority.Check(ctx); e != nil {
		return nil, known("model_authorization_unavailable", "原任务授权失效，未运行语音引擎")
	}
	runtime, e := d.runtime(ctx, r.Model)
	if e != nil {
		return nil, known("speech_runtime_unavailable", "本地语音环境尚未核验，未运行引擎")
	}
	f, info, e := d.reference(ctx, r, authority.Check)
	if e != nil {
		return nil, known("invalid_reference", "原音频引用无法核验")
	}
	defer f.Close()
	prepared, e := prepare(r, c, info.MIMEType)
	if e != nil {
		return nil, known("invalid_speech_input", "原语音参数无法冻结")
	}
	snapshot, e := prepared.Snapshot()
	if e != nil {
		return nil, known("invalid_speech_input", "原语音参数无法冻结")
	}
	if e = save(observe, "speech_prepared", snapshot, false); e != nil {
		return nil, unknown("model_observation_unconfirmed", "原语音参数尚未确认保存")
	}
	jobRoot := runtime.JobRoot()
	job, e := localspeech.CreateJob(ctx, jobRoot, authority.TaskID(), r.ApplicationID, f, localspeech.ReferenceFacts{ID: info.ID, MIMEType: info.MIMEType, ByteSize: info.ByteSize, SHA256: info.SHA256}, authority.Check)
	if job != nil {
		defer job.Close()
	}
	if e != nil {
		return nil, unknown("speech_job_unconfirmed", "语音参考与任务目录保留，尚未确认")
	}
	attempt := attemptFacts{TaskID: authority.TaskID(), ApplicationID: r.ApplicationID, Model: r.Model, PreparedSHA256: digest(snapshot), RootSHA256: digest([]byte(jobRoot))}
	raw, _ := json.Marshal(attempt)
	if e = save(observe, "speech_attempt", raw, false); e != nil {
		return nil, unknown("model_observation_unconfirmed", "原语音发出栅栏未确认，没有继续运行")
	}
	var latest *localspeech.Observation
	record := func(o localspeech.Observation) error {
		if e := validateObservation(o, attempt); e != nil {
			return e
		}
		raw, e := o.PrivateJSON()
		if e != nil {
			return e
		}
		var copy localspeech.Observation
		if decode(raw, &copy) != nil {
			return unknown("speech_observation_conflict", "语音观察无法复制")
		}
		if latest != nil && latest.JobID != copy.JobID {
			return unknown("speech_observation_conflict", "语音任务标记变化")
		}
		latest = &copy
		return save(observe, "speech_local", raw, o.State == "completed" || o.State == "failed")
	}
	result, runErr := runtime.Run(ctx, localspeech.Scope{TaskID: authority.TaskID(), ApplicationID: r.ApplicationID, Authorize: authority.Check, Observe: record}, prepared, job)
	if result != nil {
		defer result.Close()
		o := result.Observation()
		if o.TaskID != "" {
			if latest != nil {
				before, _ := latest.PrivateJSON()
				after, _ := o.PrivateJSON()
				if !bytes.Equal(before, after) {
					return nil, unknown("speech_observation_conflict", "返回结果不能覆盖最新语音观察")
				}
			}
			if e = record(o); e != nil {
				return nil, unknown("model_observation_unconfirmed", "语音真实观察保留，尚未确认交付")
			}
		}
	}
	if latest != nil && latest.CleanupUnconfirmed {
		return nil, unknown("speech_cleanup_unconfirmed", "本次语音进程回收未确认")
	}
	if latest != nil && latest.State == "failed" {
		return nil, known("speech_generation_rejected", "本地语音引擎已明确失败")
	}
	if runErr != nil || result == nil || latest == nil || latest.State != "completed" {
		return nil, unknown("speech_result_unconfirmed", "本地语音结果未确认，不会重跑")
	}
	scope := modeldelivery.Scope{TaskID: authority.TaskID(), ApplicationID: r.ApplicationID, Authorize: authority.Check, Observe: observe}
	return d.deliver(ctx, scope, result, *latest, filepath.Join(jobRoot, scope.TaskID))
}
func (d *Driver) deliver(ctx context.Context, scope modeldelivery.Scope, result RuntimeResult, facts localspeech.Observation, expectedRoot string) (json.RawMessage, error) {
	if e := scope.Authorize(ctx); e != nil {
		return nil, unknown("model_authorization_unavailable", "原语音授权已失效，保留本地原件")
	}
	root, relative, fd, x, e := result.Original(ctx, scope.Authorize)
	if e != nil {
		if fd != nil {
			fd.Close()
		}
		return nil, unknown("speech_original_unconfirmed", "原语音文件尚未确认")
	}
	if fd == nil {
		return nil, unknown("speech_original_unconfirmed", "原语音文件句柄缺失")
	}
	defer fd.Close()
	if root != expectedRoot || relative != "speech.wav" || facts.Output == nil || x != *facts.Output {
		return nil, unknown("speech_original_unconfirmed", "语音原件与最新观察不匹配")
	}
	original, e := d.Results.BindLocalOriginal(ctx, scope.TaskID, scope.ApplicationID, root, relative, fd, videoresult.LocalExpected{Name: x.Name, MIMEType: x.MIMEType, ByteSize: x.ByteSize, SHA256: x.SHA256}, scope.Authorize, scope.Observe)
	if e != nil {
		return nil, unknown("speech_staging_unconfirmed", "语音原件暂存绑定尚未确认")
	}
	defer original.Close()
	resource, e := d.Results.MaterializeLocal(ctx, scope.TaskID, scope.ApplicationID, original, scope.Authorize, scope.Observe)
	if e != nil {
		return nil, unknown("speech_materialization_unconfirmed", "语音原件保留，资源交付尚未确认")
	}
	if !matchingResource(resource, facts) {
		return nil, unknown("speech_publication_conflict", "语音资源与原件摘要不匹配")
	}
	return publicResult(resource, facts.Metrics)
}
