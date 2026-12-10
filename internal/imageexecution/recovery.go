package imageexecution

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/imageprovider"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// RecoverObserved only delivers original local bytes or a saved immediate URL.
// Native Seedream has no task query API; no code in this path calls Submit.
func (d *Driver) RecoverObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery execution.ModelRecovery, observe modeldelivery.Observer) (json.RawMessage, error) {
	if c.Kind != imageprovider.Kind {
		if driver, ok := d.Fallback.(execution.ObservedRecoverer); ok {
			return driver.RecoverObserved(ctx, r, c, recovery, observe)
		}
		return nil, unknown("model_reconciliation_unavailable", "此模型没有原任务核对端口")
	}
	authority, ok := execution.CurrentModelAuthority(ctx)
	if !ok || !authority.IsRecovery() || authority.TaskID() != recovery.TaskID || d.Results == nil || observe == nil {
		return nil, unknown("model_authority_required", "缺少原图像结果核对授权")
	}
	scope := modeldelivery.Scope{TaskID: recovery.TaskID, ApplicationID: r.ApplicationID, Authorize: authority.Check, Observe: observe}
	resource, found, err := scope.Recover(ctx, d.Results)
	if found || err != nil {
		if err != nil {
			return nil, unknown("local_result_unconfirmed", "原本地结果尚未确认，未继续外部请求")
		}
		return resourceResult(resource)
	}
	facts := imageFacts{URL: recovery.ResultURL, State: "unknown"}
	if recovery.ResultURL != "" {
		facts.State = "completed"
	}
	for _, record := range recovery.Records {
		if len(record.Private) == 0 {
			continue
		}
		var envelope struct {
			Version int             `json:"version"`
			Stage   string          `json:"stage"`
			Facts   json.RawMessage `json:"facts"`
		}
		if json.Unmarshal(record.Private, &envelope) != nil {
			return nil, unknown("model_observation_conflict", "原图像观察无法核验")
		}
		if envelope.Stage == "" {
			continue
		}
		if envelope.Version != 1 {
			return nil, unknown("model_observation_conflict", "原图像观察版本未知")
		}
		if envelope.Stage == "image_prepared" {
			var snapshot struct {
				Model string `json:"model"`
			}
			if json.Unmarshal(envelope.Facts, &snapshot) != nil || snapshot.Model != r.Model {
				return nil, unknown("model_observation_conflict", "冻结图像模型不匹配")
			}
			if _, err = imageprovider.RestorePrepared(envelope.Facts); err != nil {
				return nil, unknown("model_observation_conflict", "冻结图像输入无法核验")
			}
		}
		if envelope.Stage == "image_submit" {
			var saved imageFacts
			if json.Unmarshal(envelope.Facts, &saved) != nil {
				return nil, unknown("model_observation_conflict", "原图像结果无法核验")
			}
			if saved.State == "completed" || saved.State == "failed" {
				facts = saved
			}
		}
	}
	return d.deliver(ctx, scope, facts)
}
