package videoexecution

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/protocol"
)

// RecoverObserved has no path to Prepare(new defaults), Upload or Submit. It
// only follows the original saved task/URL under a fresh recovery capability.
func (d *Driver) RecoverObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery execution.ModelRecovery, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if !isVideo(c) {
		if driver, ok := d.Fallback.(execution.ObservedRecoverer); ok {
			return driver.RecoverObserved(ctx, r, c, recovery, observe)
		}
		return nil, unknown("model_reconciliation_unavailable", "此执行器没有原任务核对端口，没有重新提交")
	}
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok || !authority.IsRecovery() || authority.TaskID() != recovery.TaskID || observe == nil || d.Results == nil || d.Transport == nil {
		return nil, unknown("model_authority_required", "缺少原任务核对授权或交付端口")
	}
	if err := authority.Check(ctx); err != nil {
		return nil, unknown("model_authorization_unavailable", "当前核对授权不可用")
	}
	facts := providerFacts{TaskID: recovery.ProviderTaskID, ResultURL: recovery.ResultURL, State: "unknown"}
	for _, record := range recovery.Records {
		var envelope struct {
			Version int             `json:"version"`
			Stage   string          `json:"stage"`
			Facts   json.RawMessage `json:"facts"`
		}
		if len(record.Private) == 0 {
			continue
		}
		if err := json.Unmarshal(record.Private, &envelope); err != nil {
			return nil, unknown("model_observation_conflict", "原任务观察无法核验")
		}
		if envelope.Stage == "" {
			continue
		}
		if envelope.Version != 1 {
			return nil, unknown("model_observation_conflict", "原任务观察版本未知")
		}
		switch envelope.Stage {
		case "prepared":
			var snapshot struct {
				Kind  string `json:"kind"`
				Model string `json:"model"`
			}
			if json.Unmarshal(envelope.Facts, &snapshot) != nil || snapshot.Kind != c.Kind || snapshot.Model != r.Model {
				return nil, unknown("model_observation_conflict", "冻结模型与原连接不匹配")
			}
			if _, err := videoprovider.RestorePrepared(envelope.Facts); err != nil {
				return nil, unknown("model_observation_conflict", "冻结视频参数无法核验")
			}
		case "submit", "poll":
			var next providerFacts
			if json.Unmarshal(envelope.Facts, &next) != nil {
				return nil, unknown("model_observation_conflict", "原供应商观察无法核验")
			}
			if next.TaskID != "" {
				if facts.TaskID != "" && facts.TaskID != next.TaskID {
					return nil, unknown("model_observation_conflict", "供应商任务号冲突，未查询其他任务")
				}
				facts.TaskID = next.TaskID
			}
			if next.ResultURL != "" {
				facts.ResultURL = next.ResultURL
			}
			if next.State != "" {
				facts.State = next.State
			}
		}
	}
	if facts.TaskID == "" && facts.ResultURL == "" {
		return nil, unknown("provider_task_unconfirmed", "未保存供应商任务号或结果地址，不能核对，更不会重新提交")
	}
	client, err := videoprovider.NewClient(c.Kind, c.BaseURL, d.Transport)
	if err != nil {
		return nil, unknown("invalid_snapshot", "原视频连接不可用")
	}
	access := videoprovider.Access{Authorize: authority.Check, ResolveCredential: func(ctx context.Context) (string, error) {
		if err := authority.Check(ctx); err != nil {
			return "", err
		}
		return d.Catalog.Secret(ctx, c.CredentialRef)
	}}
	return d.follow(ctx, r, client, access, facts, authority, observe)
}
