package dispatch

import (
	"context"
	"encoding/json"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Core interface {
	ApplicationID() string
	PutResource(context.Context, string, string, string, []byte) (protocol.Resource, error)
	FindResource(context.Context, string, string, string, string, int64) (*protocol.Resource, error)
	Submit(context.Context, string, protocol.Execution) (protocol.Task, error)
	FindTask(context.Context, string, string, string) (*protocol.Task, error)
	Task(context.Context, string, string) (protocol.Task, error)
	CancelTask(context.Context, string, string) (protocol.Task, error)
}
type Runner struct {
	Store *Store
	Core  Core
}

func unknown(detail string) error { return fault.New(503, "dispatch_unconfirmed", detail) }

// Start issues only a newly committed admission. Existing durable records are
// observation-only; possession of a Record is never execution permission.
func (r Runner) Start(ctx context.Context, session, owner, id, fingerprint string, envelope Envelope, content []byte) (Record, error) {
	if r.Store == nil || r.Core == nil {
		return Record{}, unknown("Core 调用组件尚未连接")
	}
	envelope.Request.ApplicationID = r.Core.ApplicationID()
	record, permit, err := r.Store.AdmitOwned(ctx, owner, id, fingerprint, envelope, nil)
	if err != nil {
		return record, err
	}
	if permit != nil {
		return r.StartOwned(ctx, session, permit, content)
	}
	record, err = r.Reconcile(ctx, session, owner, id)
	if err == nil && record.Status == "prepared" {
		return r.Reconcile(ctx, session, owner, id)
	}
	return record, err
}

// Reconcile only queries known immutable resources and the original task request scope.
// Finding no task is not proof that an in-flight submission was rejected.
func (r Runner) Reconcile(ctx context.Context, session, owner, id string) (Record, error) {
	record, err := r.Store.Get(ctx, owner, id)
	if err != nil {
		return record, err
	}
	if record.Status == "erased" {
		return record, fault.New(410, "dispatch_result_erased", "此调用所属内容已永久删除，原结果已清除")
	}
	if record.Envelope.Schema != 2 {
		return record, fault.New(409, "legacy_dispatch_requires_reconcile", "旧调用需要其原属协议核对")
	}
	switch record.Status {
	case "uploading":
		input := record.Envelope.Input
		resource, err := r.Core.FindResource(ctx, session, input.Name, input.MIME, input.SHA256, input.Bytes)
		if err != nil {
			return record, err
		}
		if resource == nil {
			return record, unknown("未查到原上传回执，输入仍保留，尚未提交模型任务")
		}
		return r.Store.BindResource(ctx, owner, id, *resource)
	case "sending", "prepared":
		request := record.Envelope.Request
		task, err := r.Core.FindTask(ctx, session, request.SessionID, request.RequestID)
		if err != nil {
			return record, err
		}
		if task == nil {
			return record, unknown("尚未确认原 Core 任务；不会自动重复模型提交")
		}
		return r.Store.bindTask(ctx, owner, id, record.Status, *task)
	default:
		return record, nil
	}
}
func (r Runner) Wait(ctx context.Context, session string, record Record) (protocol.Task, error) {
	if record.TaskID == "" {
		return protocol.Task{}, unknown("原任务编号尚未确认")
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return protocol.Task{}, err
		}
		task, err := r.Core.Task(ctx, session, record.TaskID)
		if err != nil {
			return task, err
		}
		switch task.Status {
		case "completed":
			return task, nil
		case "failed", "cancelled", "interrupted":
			return task, fault.New(502, "core_task_failed", "Core 任务未完成，请核对已有结果；不会自动重新提交")
		}
		select {
		case <-ctx.Done():
			return task, ctx.Err()
		case <-ticker.C:
		}
	}
}
func (r Runner) Complete(ctx context.Context, owner, id string, value any) (Record, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return Record{}, err
	}
	return r.Store.Complete(ctx, owner, id, raw)
}
