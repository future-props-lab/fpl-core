package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type observedReport struct {
	Version     int                          `json:"schema_version"`
	Operation   string                       `json:"operation"`
	Observation Observation                  `json:"observation"`
	Validation  *integrations.ValidationFact `json:"validation,omitempty"`
}

func (m *Manager) execute(ctx context.Context, entry *job, authority Authority, snapshot integrations.ExecutionSnapshot, invocation Invocation) {
	defer m.retire(entry)
	started := time.Now()
	guard := func(ctx context.Context) error {
		if err := authority.Authorize(ctx); err != nil {
			return err
		}
		if err := m.deps.Repository.CheckExecution(ctx, snapshot, entry.operation.Operation == "call"); err != nil {
			return err
		}
		return entry.owned.Check(ctx)
	}
	observed := Observation{ErrorCode: "call_not_issued"}
	if rejected, ok := invocation.(rejectedInvocation); ok {
		observed.ErrorCode = rejected.code
	} else if err := authority.Authorize(ctx); err == nil {
		if err = m.deps.Repository.CheckExecution(ctx, snapshot, entry.operation.Operation == "call"); err == nil {
			if _, err = entry.owned.Issue(ctx); err == nil {
				observed = runInvocation(ctx, invocation, guard)
			}
		}
	}
	// Actual observations outlive request cancellation and permission changes.
	// This context is for bounded local persistence, never further external I/O.
	durable, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	report := observedReport{Version: 1, Operation: entry.operation.Operation, Observation: observed}
	if entry.operation.Operation == "validate" {
		fact := validationFact(entry.owned.ID(), snapshot, observed, time.Since(started).Milliseconds(), time.Now())
		report.Validation = &fact
	}
	raw, err := json.Marshal(report)
	if err != nil {
		entry.err = err
		entry.durableErr = err
		return
	}
	observeErr := entry.owned.Observe(durable, raw)
	if report.Validation != nil {
		validation, err := m.projectValidation(durable, *report.Validation, observed)
		if err != nil {
			// The complete observation stays in the private task journal. No
			// second call is issued to repair a local history/CAS failure.
			entry.err = err
			if outcome, known := historyConflictOutcome(err); known && (observed.Complete || !observed.Dispatched) {
				// The remote fact is known, but this old configuration may no
				// longer receive a current check. Preserve a failed validation
				// receipt rather than pretending its history was saved.
				task, settleErr := entry.owned.Settle(durable, outcome)
				entry.result.Task, entry.durableErr = task.Public(), settleErr
				return
			}
			_, persistErr := entry.owned.Unconfirmed(durable, json.RawMessage(`{"summary":"验证事实待核对"}`))
			entry.durableErr = errors.Join(observeErr, persistErr)
			return
		}
		entry.result.Validation = validation
	}
	publicResult := observed.Result
	if entry.operation.Operation == "validate" {
		publicResult = json.RawMessage(`{"summary":"集成验证已完成"}`)
	}
	if !observed.Complete && observed.Dispatched {
		if observeErr != nil {
			// Observe retains the full private file even during a SQL outage.
			// Unknown facts must not enter the immutable outcome journal:
			// doing so would reject a later genuine final acknowledgement.
			entry.err = observeErr
			entry.durableErr = entry.err
			return
		}
		task, err := entry.owned.Unconfirmed(durable, publicResult)
		entry.result.Task, entry.err = task.Public(), err
		entry.durableErr = err
		return
	}
	outcome := observedOutcome(entry.operation.Operation, observed)
	// Settle has a shared private-file fallback when SQL itself failed. A
	// received result must not disappear just because Observe could not commit.
	task, settleErr := entry.owned.Settle(durable, outcome)
	entry.result.Task, entry.err = task.Public(), settleErr
	entry.durableErr = settleErr
}

func observedOutcome(operation string, observed Observation) protocol.TaskOutcome {
	result := observed.Result
	if operation == "validate" {
		result = json.RawMessage(`{"summary":"集成验证已完成"}`)
	}
	outcome := protocol.TaskOutcome{Status: "completed", Result: result}
	if !observed.OK {
		code := observed.ErrorCode
		if code == "" {
			code = "integration_failed"
		}
		outcome.Status = "failed"
		outcome.Error = &protocol.TaskError{Code: code, Message: "集成未成功完成，保留实际回执；不会自动重新提交"}
	}
	return outcome
}

func historyConflictOutcome(err error) (protocol.TaskOutcome, bool) {
	var problem *fault.Error
	if !errors.As(err, &problem) || (problem.Code != "revision_conflict" && problem.Code != "not_found") {
		return protocol.TaskOutcome{}, false
	}
	return protocol.TaskOutcome{Status: "failed", Result: json.RawMessage(`{"summary":"原验证已结束，配置已变化，未更新当前检查历史"}`), Error: &protocol.TaskError{Code: problem.Code, Message: "验证期间配置已变化；未重试远端调用"}}, true
}

func runInvocation(ctx context.Context, invocation Invocation, authorize func(context.Context) error) (out Observation) {
	// Driver failures must not crash unrelated accounts. Once a driver was
	// entered, a panic cannot prove the request was never sent.
	defer func() {
		if recover() != nil {
			out.Complete, out.OK, out.Dispatched = false, false, true
			out.ErrorCode = "integration_driver_interrupted"
		}
	}()
	observed, err := invocation.Run(ctx, authorize)
	if err != nil && observed.ErrorCode == "" {
		observed.ErrorCode = "integration_authorization_changed"
	}
	return observed
}

func validationFact(id string, snapshot integrations.ExecutionSnapshot, observed Observation, latency int64, at time.Time) integrations.ValidationFact {
	sensitive := snapshot.Tool != nil && snapshot.Tool.SensitiveResult || snapshot.MCP != nil && snapshot.MCP.SensitiveResult
	summary := "集成验证失败，详情保留在原任务回执"
	if snapshot.Kind == "tool_api" && observed.StatusCode != nil {
		summary = fmt.Sprintf("远端返回 HTTP %d", *observed.StatusCode)
		if observed.OK {
			summary = fmt.Sprintf("HTTP %d", *observed.StatusCode)
		}
	} else if observed.Discovery != nil && observed.OK {
		summary = fmt.Sprintf("连接成功，发现 %d 个工具", len(observed.Discovery.Tools))
	}
	fact := integrations.ValidationFact{CheckID: id, Kind: snapshot.Kind, ResourceID: snapshot.ID, ResourceName: snapshot.Name, ExpectedRevision: snapshot.Revision, SensitiveResult: sensitive, OK: observed.OK, StatusCode: observed.StatusCode, LatencyMS: latency, Summary: summary, At: at, Discovery: observed.Discovery}
	if !fact.OK {
		fact.Discovery = nil
	}
	return fact
}

func (m *Manager) projectValidation(ctx context.Context, fact integrations.ValidationFact, observed Observation) (json.RawMessage, error) {
	check, err := m.deps.Repository.RecordValidation(ctx, fact)
	if err != nil {
		return nil, err
	}
	if fact.Kind == "tool_api" {
		return validationOutput(fact.Kind, map[string]any{"check": check, "response_preview": observed.Preview, "content_type": observed.ContentType})
	}
	server, err := m.deps.Repository.Record(ctx, "mcp", fact.ResourceID)
	if err != nil {
		return nil, err
	}
	tools, err := m.deps.Repository.MCPTools(ctx, fact.ResourceID)
	if err != nil {
		return nil, err
	}
	if len(tools) > 1000 {
		return nil, fault.New(503, "integration_corrupt", "保留的 MCP 工具目录超过支持范围")
	}
	return validationOutput(fact.Kind, map[string]any{"check": check, "server": server, "tools": tools})
}

func validationOutput(kind string, value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return integrations.ProjectValidation(kind, raw)
}
