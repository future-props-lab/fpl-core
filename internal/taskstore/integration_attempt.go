package taskstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// OwnedIntegration is a live server capability, not an executable task ID. Only
// newly admitted work returns one; retries/imports/restarts never regain it.
type OwnedIntegration struct {
	store          *Store
	task           Task
	binding, nonce string
	observed       atomic.Bool
}

func (*OwnedIntegration) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("私有集成执行句柄不能序列化")
}
func (a *OwnedIntegration) ID() string {
	if a == nil {
		return ""
	}
	return a.task.ID
}
func (a *OwnedIntegration) live() error {
	if a == nil || a.store == nil || a.task.ID == "" || a.binding == "" || a.nonce == "" {
		return fault.New(409, "integration_not_owned", "缺少当前集成执行句柄")
	}
	return nil
}

func (s *Store) BeginIntegration(ctx context.Context, request Request, binding IntegrationBinding) (Task, *OwnedIntegration, error) {
	connection, err := NewIntegrationConnection(binding)
	if err != nil {
		return Task{}, nil, err
	}
	preview := Task{Request: request, Connection: connection, ExecutionProtocol: 2}
	if Credential(ctx) == "" || request.ApplicationID != "core" || request.SessionID != "" || request.Capability != "tools" || len(request.Messages) > 0 || len(request.Tools) > 0 || len(request.ResourceIDs) > 0 || ExecutionOwner(preview) != IntegrationOwner {
		return Task{}, nil, fault.New(422, "invalid_integration_task", "集成任务身份或范围无效")
	}
	task, created, err := s.Admit(ctx, request, connection)
	if err != nil || !created {
		return task, nil, err
	}
	nonce, err := newID()
	if err != nil {
		return task, nil, err
	}
	identity, err := outcomeBinding(task)
	if err != nil {
		return task, nil, err
	}
	key, err := integrationAttemptKey(task.ID)
	if err != nil {
		return task, nil, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		journal := integrationAttempt{Schema: 1, Nonce: nonce, Binding: identity, Phase: "prepared"}
		raw, err := json.Marshal(journal)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO configs(id,revision,value) VALUES(?,0,?)", key, string(raw)); err != nil {
			return err
		}
		task, err = s.transitionTx(ctx, tx, task.ID, "queued", func(current *Task) error {
			actual, err := outcomeBinding(*current)
			if err != nil {
				return err
			}
			if actual != identity || ExecutionOwner(*current) != IntegrationOwner {
				return fault.New(409, "task_owner_mismatch", "任务归属已改变")
			}
			current.Status = "running"
			return nil
		})
		return err
	})
	if err != nil {
		return task, nil, err
	}
	// The returned task is caller-owned. Do not share its mutable request maps
	// or connection bytes with the private settlement snapshot.
	frozen := task
	raw, err := json.Marshal(task.Request)
	if err != nil {
		return task, nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err = decoder.Decode(&frozen.Request); err != nil {
		return task, nil, err
	}
	frozen.Connection = bytes.Clone(task.Connection)
	return task, &OwnedIntegration{store: s, task: frozen, binding: identity, nonce: nonce}, nil
}

// Issue atomically retires the one unissued claim before any external I/O.
// A second call cannot issue again, even after a lost acknowledgement.
func (a *OwnedIntegration) Issue(ctx context.Context) (task Task, err error) {
	if err = a.live(); err != nil {
		return task, err
	}
	err = sqlite.Transaction(ctx, a.store.db, func(tx *sql.Tx) error {
		journal, revision, err := a.proof(ctx, tx)
		if err != nil {
			return err
		}
		if journal.Phase != "prepared" {
			return fault.New(409, "integration_already_issued", "集成任务已领取；不会再次提交")
		}
		task, err = a.store.transitionTx(ctx, tx, a.ID(), "running", func(current *Task) error {
			if err := a.checkBinding(*current); err != nil {
				return err
			}
			current.Status = "processing"
			return nil
		})
		if err != nil {
			return err
		}
		journal.Phase, journal.Issued = "issued", true
		return writeIntegrationAttempt(ctx, tx, a.ID(), journal, revision)
	})
	return
}

// Check is an I/O guard, not user authorization. The controller must compose
// it with current browser/grant/config checks, all outside SQL write locks.
func (a *OwnedIntegration) Check(ctx context.Context) error {
	if err := a.live(); err != nil {
		return err
	}
	journal, _, err := a.proof(ctx, a.store.db)
	if err != nil {
		return err
	}
	if journal.Phase != "issued" {
		return fault.New(409, "integration_not_running", "集成任务不再接受外部调用")
	}
	task, err := a.store.Task(ctx, a.ID())
	if err != nil {
		return err
	}
	if err = a.checkBinding(task); err != nil {
		return err
	}
	if task.Status != "processing" {
		return fault.New(409, "integration_not_running", "集成任务已中断或结束")
	}
	return nil
}

func (a *OwnedIntegration) checkBinding(task Task) error {
	binding, err := outcomeBinding(task)
	if err != nil {
		return err
	}
	if binding != a.binding || ExecutionOwner(task) != IntegrationOwner {
		return fault.New(409, "task_owner_mismatch", "集成任务与原领取事实不一致")
	}
	return nil
}
