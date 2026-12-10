package integrationrun

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Reconcile repairs only saved validation facts. It never prepares a driver or
// regains a claim. Imported/unknown journals remain visible but unadopted.
func (m *Manager) Reconcile(ctx context.Context, authority Authority, id string) error {
	if authority.Authorize == nil {
		return fault.New(403, "browser_session_required", "检查核对需要原浏览器会话")
	}
	if err := authority.Authorize(ctx); err != nil {
		return err
	}
	if m.active(id) != nil {
		return fault.New(409, "task_busy", "验证执行器尚未退出，请等待原回执")
	}
	evidence, err := m.deps.Tasks.IntegrationReport(ctx, id)
	if err != nil {
		return err
	}
	if !validationTask(evidence.Task) {
		return fault.New(404, "not_found", "验证任务不存在")
	}
	if evidence.Task.Outcome != nil && (evidence.Task.Outcome.Status == "completed" || evidence.Task.Outcome.Status == "failed") {
		if err = m.deps.Tasks.AcknowledgeIntegration(ctx, id); err != nil {
			return err
		}
		m.forgetFailure(id)
		return authority.Authorize(ctx)
	}
	if (evidence.Phase == "prepared" || evidence.Phase == "unissued") && !evidence.Issued {
		if _, err = m.deps.Tasks.SettleUnissuedIntegration(ctx, evidence); err != nil {
			return err
		}
		m.forgetFailure(id)
		return authority.Authorize(ctx)
	}
	var report observedReport
	decoder := json.NewDecoder(bytes.NewReader(evidence.Value))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&report) != nil || decoder.Decode(new(any)) != io.EOF || report.Version != 1 || report.Operation != "validate" || report.Validation == nil || report.Validation.CheckID != id || report.Validation.ResourceID != evidence.Task.Request.ConnectionID || report.Validation.Kind != evidence.Task.Request.Model {
		return fault.New(409, "integration_journal_unrecognized", "原验证观察不可识别，保留原件待核对")
	}
	if !report.Observation.Complete && report.Observation.Dispatched {
		_, err = m.deps.Tasks.ProjectIntegrationPartial(ctx, evidence, json.RawMessage(`{"summary":"验证结果未确认，原观察已保留"}`))
		if err != nil {
			return err
		}
		return fault.New(409, "validation_result_unknown", "原验证结果仍未确认；不会自动重新验证")
	}
	outcome := observedOutcome("validate", report.Observation)
	if _, err = m.projectValidation(ctx, *report.Validation, report.Observation); err != nil {
		var known bool
		if outcome, known = historyConflictOutcome(err); !known {
			return err
		}
	}
	if _, err = m.deps.Tasks.SettleIntegrationReport(ctx, evidence, outcome); err != nil {
		return err
	}
	m.forgetFailure(id)
	return authority.Authorize(ctx)
}

func (m *Manager) forgetFailure(id string) {
	m.mu.Lock()
	delete(m.errors, id)
	m.mu.Unlock()
}

func validationTask(task taskstore.Task) bool {
	return task.Request.Kind == "integration" && task.Request.ApplicationID == "core" && (task.Request.Model == "tool_api" || task.Request.Model == "mcp")
}

func (m *Manager) Task(ctx context.Context, authority Authority, id string) (protocol.Task, error) {
	if authority.Authorize == nil {
		return protocol.Task{}, fault.New(403, "browser_session_required", "集成任务需要原浏览器会话")
	}
	if err := authority.Authorize(ctx); err != nil {
		return protocol.Task{}, err
	}
	task, err := m.deps.Tasks.Task(ctx, id)
	if err != nil {
		return protocol.Task{}, err
	}
	model := task.Request.Model
	if task.Request.ApplicationID != "core" || task.Request.Kind != "integration" || model != "tool_api" && model != "mcp" && model != "tool_api.call" && model != "mcp.call" {
		return protocol.Task{}, fault.New(404, "not_found", "集成任务不存在")
	}
	if err = authority.Authorize(ctx); err != nil {
		return protocol.Task{}, err
	}
	return task.Public(), nil
}

func (m *Manager) Events(ctx context.Context, authority Authority, id string, after int64) ([]protocol.TaskEvent, error) {
	if after < 0 {
		return nil, fault.New(422, "validation", "事件位置无效")
	}
	if _, err := m.Task(ctx, authority, id); err != nil {
		return nil, err
	}
	events, err := m.deps.Tasks.Events(ctx, id, after)
	if err != nil {
		return nil, err
	}
	if err = authority.Authorize(ctx); err != nil {
		return nil, err
	}
	out := make([]protocol.TaskEvent, 0, len(events))
	for _, event := range events {
		out = append(out, protocol.TaskEvent{Sequence: event.Sequence, Kind: event.Kind, Value: event.Value, CreatedAt: event.CreatedAt})
	}
	return out, nil
}
