package taskstore

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// CancelQueuedModelTask proves non-issuance in the same transaction as the
// queued CAS. Status alone is insufficient: old/unknown evidence is retained.
func (s *Store) CancelQueuedModelTask(ctx context.Context, id string) (Task, error) {
	return s.Transition(ctx, id, "queued", func(task *Task) error {
		if task.ExecutionProtocol != 2 || ExecutionOwner(*task) != ModelOwner || modelHasExecutionEvidence(*task) {
			return fault.New(409, "task_issuance_unconfirmed", "原任务没有完整的未发出证明，不能按排队任务取消")
		}
		if err := markModelUnissued(task); err != nil {
			return err
		}
		task.Status = "cancelled"
		if !modelCancelledBeforeIssue(*task) {
			return fault.New(409, "task_issuance_unconfirmed", "未发出回执尚未确认")
		}
		return nil
	})
}
