package apphost

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func editorBlocked(code, detail string, state EditorSummary) error {
	raw, _ := json.Marshal(state)
	return &fault.Error{Status: 409, Code: code, Detail: detail, Current: raw}
}
func (b *EditorBarrier) Ready() bool { b.mu.Lock(); defer b.mu.Unlock(); return !b.paused() }
func (b *EditorBarrier) PrepareStop(ctx context.Context, operation string) error {
	state, err := b.command(ctx, "begin", operation)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		b.mu.Lock()
		saved := b.inflight == 0
		failures := []string{}
		for _, row := range b.state.Sessions {
			if row.Ack != operation {
				saved = false
			}
			if row.Error != "" {
				failures = append(failures, row.Error)
			}
		}
		state = b.summary()
		b.mu.Unlock()
		if len(failures) > 0 {
			sort.Strings(failures)
			if len(failures) > 3 {
				failures = failures[:3]
			}
			return editorBlocked("editor_save_failed", "编辑窗口保存失败："+strings.Join(failures, "；")+"。服务仍保留运行", state)
		}
		if saved {
			state, err = b.command(ctx, "finish", operation)
			if err != nil {
				return err
			}
			if state.Phase == "ready" {
				return nil
			}
			return editorBlocked("application_stop_blocked", "任务或回执尚未核清，服务仍保留运行", state)
		}
		select {
		case <-ctx.Done():
			b.mu.Lock()
			count := len(b.state.Sessions)
			b.mu.Unlock()
			return editorBlocked("editor_not_saved", fmt.Sprintf("仍有 %d 个编辑窗口或写入未确认保存，服务仍保留运行", count), state)
		case <-ticker.C:
		}
	}
}

// DiscardSaves is the explicit operator-authorized recovery path. It releases
// every retained editor lease and records the decision before PrepareStop runs.
// It is only reachable from an authenticated local control request that the
// desktop shell sends after the user chooses to abandon unsaved content.
func (b *EditorBarrier) DiscardSaves(ctx context.Context, operation string) error {
	b.commands.Lock()
	defer b.commands.Unlock()
	if len(operation) < 1 || len(operation) > 100 {
		return fault.New(422, "validation", "操作编号无效")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.paused() && b.state.Operation != operation {
		return fault.New(409, "revision_conflict", "另一停止操作尚未完成")
	}
	next := b.copy()
	count := len(next.Sessions)
	next.Phase = "saving"
	next.Operation = operation
	next.Sessions = map[string]editorLease{}
	next.Blocked = nil
	if count > 0 {
		next.LastDiscard = &editorDiscard{Operation: operation, At: time.Now().UTC().Format(time.RFC3339), Sessions: count}
	}
	return b.persist(next)
}

// Resume is an explicit operator action. Failed/in-progress saves retain their
// editor identities; only an already completed barrier can clear old leases.
func (b *EditorBarrier) Resume(ctx context.Context) error {
	b.mu.Lock()
	operation := b.state.Operation
	b.mu.Unlock()
	if operation == "" {
		return nil
	}
	_, err := b.command(ctx, "resume", operation)
	return err
}
func (b *EditorBarrier) resumeCompleted(ctx context.Context) error {
	b.mu.Lock()
	completed := b.state.Phase == "ready"
	b.mu.Unlock()
	if completed {
		return b.Resume(ctx)
	}
	return nil
}
