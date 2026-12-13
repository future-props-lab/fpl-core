package stopcheck

import (
	"context"
	"fmt"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type References interface {
	ResumePending(context.Context) error
}

type Dispatch interface {
	LifecycleBlockers(context.Context) ([]protocol.LifecycleBlocker, error)
}

// WithReferences settles pending decisions before checking owned ledgers.
func WithReferences(ctx context.Context, refs References, checks []Ledger) ([]protocol.LifecycleBlocker, error) {
	if refs == nil {
		return nil, fmt.Errorf("引用回执端口未连接")
	}
	if err := refs.ResumePending(ctx); err != nil {
		return nil, err
	}
	return Ledgers(ctx, checks)
}

// WithDispatch requires a dispatch provider and reports its blockers first.
// A failed check must never return a partial list as a shutdown decision.
func WithDispatch(ctx context.Context, refs References, calls Dispatch, checks []Ledger) ([]protocol.LifecycleBlocker, error) {
	if refs == nil || calls == nil {
		return nil, fmt.Errorf("应用停止核查端口未配置")
	}
	if err := refs.ResumePending(ctx); err != nil {
		return nil, err
	}
	remote, err := calls.LifecycleBlockers(ctx)
	if err != nil {
		return nil, err
	}
	local, err := Ledgers(ctx, checks)
	if err != nil {
		return nil, err
	}
	return append(remote, local...), nil
}
