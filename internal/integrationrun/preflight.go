package integrationrun

import (
	"context"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

// Source validation records a failed check for invalid local schema/runtime
// preparation, without starting an external task or opening a connection.
func (m *Manager) preflightValidation(ctx context.Context, authority Authority, snapshot integrations.ExecutionSnapshot) (protocol.Task, *Handle, error) {
	if err := authority.Authorize(ctx); err != nil {
		return protocol.Task{}, nil, err
	}
	if err := m.deps.Repository.CheckExecution(ctx, snapshot, false); err != nil {
		return protocol.Task{}, nil, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return protocol.Task{}, nil, err
	}
	fact := validationFact(id.String(), snapshot, Observation{}, 0, time.Now())
	fact.Summary = "本地输入或集成运行环境未通过验证，未发出远端请求"
	validation, err := m.projectValidation(ctx, fact, Observation{})
	if err != nil {
		return protocol.Task{}, nil, err
	}
	entry := &job{done: make(chan struct{}), result: Result{Validation: validation}}
	close(entry.done)
	return protocol.Task{}, &Handle{job: entry}, nil
}
