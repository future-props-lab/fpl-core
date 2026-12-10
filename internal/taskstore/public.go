package taskstore

import "github.com/future-props-lab/fpl-core/packages/go/protocol"

func (t Task) Public() protocol.Task {
	var problem *protocol.TaskError
	if t.Error != nil {
		problem = &protocol.TaskError{Code: t.Error.Code, Message: t.Error.Message}
	}
	return protocol.Task{ID: t.ID, Request: t.Request, Status: t.Status, Progress: t.Progress, Text: t.Text, Result: t.Result, Error: problem, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, ProviderTaskID: t.ProviderTaskID, Outcome: t.Outcome, CanResume: !hasOutcomePrecisionReview(t) && (t.Outcome == nil || t.Outcome.Status == "interrupted") && (t.ProviderTaskID != "" || t.ResultURL != "" || hasModelQueryEvidence(t)) && (t.Status == "failed" || t.Status == "cancelled" || t.Status == "interrupted" || t.Status == "recoverable" || t.Status == "waiting_input" || t.Status == "waiting_auth")}
}
