package execution

import (
	"context"
	"encoding/json"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func (b *Broker) scheduleLocked(t taskstore.Task) {
	if b.closing || b.quiescing || t.Status != "queued" || taskstore.ExecutionOwner(t) != taskstore.ModelOwner || b.active[t.ID] != nil || retiredTask(t) {
		return
	}
	run, cancel := context.WithTimeout(context.Background(), time.Hour)
	b.active[t.ID] = cancel
	b.wg.Add(1)
	go b.run(run, t.ID)
}

// ResumeNativeQueue claims only queued ModelOwner work, which cannot yet have issued a provider call.
// Integrations, unknown owners, legacy and issued work never enter this path.
func (b *Broker) ResumeNativeQueue(ctx context.Context) error {
	rows, err := b.Store.Tasks(ctx, true)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range rows {
		if t.Status != "queued" || taskstore.ExecutionOwner(t) != taskstore.ModelOwner {
			continue
		}
		if retiredTask(t) {
			if _, err = b.Store.Transition(ctx, t.ID, t.Status, func(task *taskstore.Task) error {
				task.Status = "interrupted"
				task.Error = &taskstore.TaskError{Code: "connection_retired", Message: "原接入已退役，未重新提交；历史回执和文件保留"}
				return nil
			}); err != nil {
				return err
			}
			continue
		}
		cfg, err := b.Store.Config(ctx, "lifecycle:"+t.Request.ApplicationID, json.RawMessage(`{}`))
		if err != nil {
			return err
		}
		var gate struct {
			Paused bool `json:"paused"`
		}
		if err := json.Unmarshal(cfg.Value, &gate); err != nil {
			return err
		}
		if gate.Paused {
			continue
		}
		b.scheduleLocked(t)
	}
	return nil
}
