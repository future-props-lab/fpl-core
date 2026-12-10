package assistantturn

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (m *Manager) settleInvalid(owned assistant.OwnedRun) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	message := "运行输入回执无效，没有重发原生请求"
	_, err := owned.Finish(ctx, "failed", &message)
	m.remember(err)
}

func (m *Manager) execute(ctx context.Context, key runKey, job *liveRun, scope Scope, input protocol.AssistantRunInput, detail protocol.AssistantRunDetail, connection Connection) {
	defer m.release()
	defer close(job.done)
	defer job.cancel()
	defer func() {
		m.mu.Lock()
		if m.entries[key] == job {
			delete(m.entries, key)
		}
		m.mu.Unlock()
	}()
	outcome, err := m.run(ctx, job, scope, input, detail, connection)
	status := "failed"
	message := "Agent 运行失败，请核对连接和权限"
	switch {
	case job.userCancelled.Load():
		status = "cancelled"
		message = ""
	case err != nil && ctx.Err() != nil:
		status = "interrupted"
		message = "运行已经中断，未重发原生请求"
	case err != nil:
		var public *fault.Error
		if errors.As(err, &public) {
			message = public.Detail
		}
	case outcome.Status == "completed" || outcome.Status == "paused":
		status = "completed"
		message = ""
	case outcome.Status == "unknown":
		status = "interrupted"
		message = "Agent 运行结果待核实，未重发请求"
	}
	text := []rune(message)
	if len(text) > 1000 {
		message = string(text[:1000])
	}
	var reason *string
	if message != "" {
		reason = &message
	}
	// Reaping has finished. Cleanup must still record an unknown/cancelled
	// outcome even when the original HTTP context or session has ended.
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = job.owned.Finish(cleanup, status, reason)
	m.remember(err)
}

func (m *Manager) run(ctx context.Context, job *liveRun, scope Scope, input protocol.AssistantRunInput, detail protocol.AssistantRunDetail, connection Connection) (codeagents.DialogueOutcome, error) {
	if err := scope.Authorize(ctx); err != nil {
		return codeagents.DialogueOutcome{}, err
	}
	prepared, err := m.prepare(ctx, scope, job.owned, detail, input)
	if err != nil {
		return codeagents.DialogueOutcome{}, err
	}
	if len(prepared.Skills) > 0 {
		if err = job.owned.StoreSkillSnapshots(ctx, prepared.Skills); err != nil {
			return codeagents.DialogueOutcome{}, err
		}
	}
	snapshot, err := assistant.BuildDialogueSnapshot(detail.Run, prepared.Skills, prepared.MayWrite)
	if err != nil {
		return codeagents.DialogueOutcome{}, err
	}
	if prepared.Tool == nil || snapshot.ImageGeneration && (prepared.SaveImage == nil || prepared.ImageReceipt == nil) {
		return codeagents.DialogueOutcome{}, fault.New(503, "assistant_executor_unavailable", "运行工具或图片原件端口未连接")
	}
	check := func(ctx context.Context) error {
		if err := scope.Authorize(ctx); err != nil {
			return err
		}
		return job.owned.CheckRunning(ctx)
	}
	callbacks := codeagents.DialogueCallbacks{
		Event: func(ctx context.Context, raw json.RawMessage) error {
			if err := scope.Authorize(ctx); err != nil {
				return err
			}
			_, err := job.owned.Append(ctx, raw)
			return err
		},
		Tool: func(ctx context.Context, name string, args json.RawMessage) (codeagents.DialogueToolResult, error) {
			if err := assistant.ValidateDialogueTool(name, args); err != nil {
				return codeagents.DialogueToolResult{}, err
			}
			if err := check(ctx); err != nil {
				return codeagents.DialogueToolResult{}, err
			}
			if (name == "write_file" || name == "integration") && (input.Mode != "agent" || !prepared.MayWrite) {
				return codeagents.DialogueToolResult{}, fault.New(403, "write_tool_forbidden", "当前运行只读")
			}
			return prepared.Tool(ctx, name, args)
		},
		Heartbeat: func(ctx context.Context) error {
			if err := scope.Authorize(ctx); err != nil {
				return err
			}
			return job.owned.Heartbeat(ctx)
		},
		ClaimInstruction: func(ctx context.Context, ready bool) (json.RawMessage, error) {
			if err := scope.Authorize(ctx); err != nil {
				return nil, err
			}
			return job.owned.ClaimInstruction(ctx, ready)
		},
		InstructionReceipt: job.owned.SettleInstruction,
	}
	if prepared.SaveImage != nil {
		callbacks.SaveImage = func(ctx context.Context, id string, r io.Reader, n int64) (json.RawMessage, error) {
			if err := check(ctx); err != nil {
				return nil, err
			}
			return prepared.SaveImage(ctx, id, r, n)
		}
	}
	if prepared.ImageReceipt != nil {
		callbacks.ImageReceipt = func(ctx context.Context, id string) (json.RawMessage, error) {
			if err := scope.Authorize(ctx); err != nil {
				return nil, err
			}
			return prepared.ImageReceipt(ctx, id)
		}
	}
	return connection.Execute(ctx, snapshot.Prompt, snapshot.Images, snapshot.ImageGeneration, callbacks, scope.Authorize)
}
