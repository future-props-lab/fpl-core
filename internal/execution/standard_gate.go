package execution

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// StandardGate keeps old query-only recoverers reachable without retaining an
// admission path to their submit methods. It is installed at the tenant root.
type StandardGate struct {
	Active     Driver
	Historical Driver
}

func (d *StandardGate) Validate(r protocol.Execution, c catalog.Connection) error {
	if !catalog.ActiveKind(c.Kind) || r.Kind == "local" {
		return fault.New(410, "connection_retired", "此接入已退役，请配置标准协议服务；原任务与文件保留")
	}
	return d.Active.Validate(r, c)
}
func (d *StandardGate) ValidateContext(ctx context.Context, r protocol.Execution, c catalog.Connection) error {
	if e := d.Validate(r, c); e != nil {
		return e
	}
	if v, ok := d.Active.(ContextValidator); ok {
		return v.ValidateContext(ctx, r, c)
	}
	return nil
}
func (d *StandardGate) Execute(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit) (json.RawMessage, error) {
	if e := d.Validate(r, c); e != nil {
		return nil, &OutcomeError{Code: "connection_retired", Message: "此执行入口已退役，没有重新提交"}
	}
	return d.Active.Execute(ctx, r, c, emit)
}
func (d *StandardGate) ExecuteObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if e := d.Validate(r, c); e != nil {
		return nil, &OutcomeError{Code: "connection_retired", Message: "此执行入口已退役，没有重新提交"}
	}
	if v, ok := d.Active.(ObservedDriver); ok {
		return v.ExecuteObserved(ctx, r, c, emit, observe)
	}
	return d.Active.Execute(ctx, r, c, emit)
}
func (d *StandardGate) RecoverObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery ModelRecovery, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	driver := d.Active
	if !catalog.ActiveKind(c.Kind) {
		driver = d.Historical
	}
	if v, ok := driver.(ObservedRecoverer); ok {
		return v.RecoverObserved(ctx, r, c, recovery, observe)
	}
	return nil, &OutcomeError{Code: "recovery_unavailable", Message: "原执行器没有可用的只读核对端口", Uncertain: true}
}
func retiredTask(t taskstore.Task) bool {
	var c catalog.Connection
	return json.Unmarshal(t.Connection, &c) == nil && (catalog.RetiredKind(c.Kind) || t.Request.Kind == "local")
}
