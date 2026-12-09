package apphost

import (
	"context"
	"encoding/json"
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
			return editorBlocked("editor_not_saved", "仍有编辑窗口或写入未确认保存，服务仍保留运行", state)
		case <-ticker.C:
		}
	}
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
