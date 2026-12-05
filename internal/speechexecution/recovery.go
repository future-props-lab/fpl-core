package speechexecution

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// RecoverObserved never resolves an installed runtime, reads a reference or
// starts an engine. Only the last trusted observation may select an original.
func (d *Driver) RecoverObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery execution.ModelRecovery, observe modeldelivery.Observer) (json.RawMessage, error) {
	if !handles(c) {
		if other, ok := d.Fallback.(execution.ObservedRecoverer); ok {
			return other.RecoverObserved(ctx, r, c, recovery, observe)
		}
		return nil, unknown("model_reconciliation_unavailable", "此模型没有原任务核对端口")
	}
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok || !authority.IsRecovery() || authority.TaskID() != recovery.TaskID || observe == nil || d.Results == nil || d.Runtime == nil {
		return nil, unknown("model_authority_required", "缺少原语音结果核对授权")
	}
	if e := authority.Check(ctx); e != nil {
		return nil, unknown("model_authorization_unavailable", "原任务核对授权不可用")
	}
	attempt, latest, e := recoveryFacts(r, c, recovery.TaskID, recovery.Records)
	if e != nil {
		return nil, e
	}
	// Cleanup/partial facts take precedence even over an earlier staged result.
	if latest.CleanupUnconfirmed {
		return nil, unknown("speech_cleanup_unconfirmed", "原语音进程回收尚未确认")
	}
	if latest.State == "failed" {
		return nil, known("speech_generation_rejected", "本地语音引擎已明确失败")
	}
	if latest.State != "completed" {
		return nil, unknown("speech_result_unconfirmed", "原语音没有完整确认结果，不会重新推理")
	}
	scope := modeldelivery.Scope{TaskID: recovery.TaskID, ApplicationID: r.ApplicationID, Authorize: authority.Check, Observe: observe}
	resource, found, e := d.Results.RecoverIfPresent(ctx, scope.TaskID, scope.ApplicationID, scope.Authorize, scope.Observe)
	if found || e != nil {
		if e != nil {
			return nil, unknown("speech_staging_unconfirmed", "原语音暂存尚未确认，不会回源或重跑")
		}
		if !matchingResource(resource, latest) {
			return nil, unknown("speech_publication_conflict", "语音资源与原件摘要不匹配")
		}
		return publicResult(resource, latest.Metrics)
	}
	root, e := d.Runtime.JobRoot(ctx, r.Model)
	if e != nil || digest([]byte(root)) != attempt.RootSHA256 {
		return nil, unknown("speech_job_root_unavailable", "原语音任务根不能核对")
	}
	if actual, e := privatefile.CheckRoot(root); e != nil || actual != root {
		return nil, unknown("speech_job_root_unavailable", "原语音任务根不能核对")
	}
	result, e := localspeech.OpenCompletedJob(ctx, root, scope.TaskID, scope.ApplicationID, latest, scope.Authorize)
	if e != nil {
		return nil, unknown("speech_original_unconfirmed", "原语音完成回执与文件不能核对")
	}
	defer result.Close()
	return d.deliver(ctx, scope, result, latest, filepath.Join(root, scope.TaskID))
}

func recoveryFacts(r protocol.Execution, c catalog.Connection, taskID string, records []taskstore.ModelObservation) (attemptFacts, localspeech.Observation, error) {
	var attempt attemptFacts
	var latest localspeech.Observation
	var preparedRaw []byte
	conflict := func() (attemptFacts, localspeech.Observation, error) {
		return attemptFacts{}, localspeech.Observation{}, unknown("speech_observation_conflict", "原语音冻结输入与最新观察不能核对")
	}
	if r.Kind != "local" || r.Capability != "speech_synthesis" || len(r.ResourceIDs) != 1 || len(r.Tools) != 0 || c.BaseURL != "" || c.CredentialRef != "" {
		return conflict()
	}
	for _, record := range records {
		if len(record.Private) == 0 {
			continue
		}
		var tag struct {
			Stage string `json:"stage"`
		}
		if json.Unmarshal(record.Private, &tag) != nil {
			return conflict()
		}
		if !strings.HasPrefix(tag.Stage, "speech_") {
			continue
		}
		var env envelope
		if decode(record.Private, &env) != nil || env.Version != 1 {
			return conflict()
		}
		switch env.Stage {
		case "speech_prepared":
			p, e := localspeech.RestorePrepared(env.Facts)
			if e != nil || p.Model() != r.Model || p.Kind() != c.Kind || p.Reference().ID != r.ResourceIDs[0] || len(preparedRaw) > 0 && !bytes.Equal(preparedRaw, env.Facts) || attempt.TaskID != "" {
				return conflict()
			}
			preparedRaw = append([]byte(nil), env.Facts...)
		case "speech_attempt":
			var next attemptFacts
			if decode(env.Facts, &next) != nil || len(preparedRaw) == 0 || next.TaskID != taskID || next.ApplicationID != r.ApplicationID || next.Model != r.Model || next.PreparedSHA256 != digest(preparedRaw) || !validSHA(next.RootSHA256) || attempt.TaskID != "" && attempt != next {
				return conflict()
			}
			attempt = next
		case "speech_local":
			var next localspeech.Observation
			if attempt.TaskID == "" || decode(env.Facts, &next) != nil || validateObservation(next, attempt) != nil || latest.JobID != "" && latest.JobID != next.JobID {
				return conflict()
			}
			latest = next
		default:
			return conflict()
		}
	}
	if attempt.TaskID == "" || latest.TaskID == "" {
		return conflict()
	}
	return attempt, latest, nil
}
