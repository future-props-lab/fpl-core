package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// SettleUnissuedIntegration is explicit local reconciliation of an exact
// private prepared journal. It never infers "not sent" from an imported marker
// or an issued/unknown attempt, and cannot construct an execution handle.
func (s *Store) SettleUnissuedIntegration(ctx context.Context, evidence IntegrationReport) (Task, error) {
	if evidence.store != s || evidence.binding == "" {
		return Task{}, fault.New(409, "integration_not_owned", "缺少本账号领取事实")
	}
	// Serialize file observation with the local retirement fence. Issue uses
	// the same SQL phase CAS, so exactly one of issue/unissued may win.
	s.outcomeMu.Lock()
	current, err := s.IntegrationReport(ctx, evidence.Task.ID)
	if err != nil {
		s.outcomeMu.Unlock()
		return Task{}, err
	}
	if current.binding != evidence.binding || (current.Phase != "prepared" && current.Phase != "unissued") || current.Issued || len(current.Value) != 0 {
		s.outcomeMu.Unlock()
		return Task{}, fault.New(409, "integration_already_issued", "任务发出状态不可证明，原事实保留待核对")
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		journal, revision, err := readIntegrationAttempt(ctx, tx, current.Task.ID)
		if err != nil {
			return err
		}
		if journal.Binding != current.binding || (journal.Phase != "prepared" && journal.Phase != "unissued") || journal.Issued || len(journal.Report) != 0 {
			return fault.New(409, "integration_already_issued", "任务发出状态已变化；未登记为未发出")
		}
		if journal.Phase == "unissued" {
			return nil
		}
		journal.Phase = "unissued"
		return writeIntegrationAttempt(ctx, tx, current.Task.ID, journal, revision)
	})
	s.outcomeMu.Unlock()
	if err != nil {
		return Task{}, err
	}
	snapshot := current.Task
	snapshot.Status = "processing" // receipt delivery only; no worker is created
	outcome := protocol.TaskOutcome{Status: "failed", Result: json.RawMessage(`{"summary":"原集成执行在发出前中断，未重新提交"}`), Error: &TaskError{Code: "integration_not_issued", Message: "已核对本服务私有账本，原请求未发出"}}
	task, err := s.Settle(ctx, snapshot, outcome)
	if err != nil {
		return task, err
	}
	return task, s.AcknowledgeIntegration(ctx, task.ID)
}
