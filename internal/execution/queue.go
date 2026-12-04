package execution

import (
	"context"
	"encoding/json"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func (b *Broker) scheduleLocked(t taskstore.Task) {
	if b.closing || b.quiescing || t.Status != "queued" || t.ExecutionProtocol != 2 || b.active[t.ID] != nil {
		return
	}
	run, cancel := context.WithTimeout(context.Background(), time.Hour)
	b.active[t.ID] = cancel
	b.wg.Add(1)
	go b.run(run, t.ID)
}

// ResumeNativeQueue claims only Go protocol-2 queued work, which cannot yet have issued a provider call.
// Legacy, running, interrupted and recoverable records never enter this path.
func (b *Broker) ResumeNativeQueue(ctx context.Context) error {
	rows, err := b.Store.Tasks(ctx, true)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range rows {
		if t.Status != "queued" || t.ExecutionProtocol != 2 {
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
