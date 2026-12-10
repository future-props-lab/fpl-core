// Package imageexecution retains query-only delivery of original image receipts.
package imageexecution

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
)

type Driver struct {
	Fallback  execution.Driver
	Catalog   catalog.Catalog
	Results   modeldelivery.Sink
	Transport http.RoundTripper
}

func (*Driver) Validate(protocol.Execution, catalog.Connection) error {
	return fault.New(410, "connection_retired", "原生图像主动入口已退役，请使用兼容服务")
}
func (d *Driver) ValidateContext(_ context.Context, r protocol.Execution, c catalog.Connection) error {
	return d.Validate(r, c)
}
func (*Driver) Execute(context.Context, protocol.Execution, catalog.Connection, execution.Emit) (json.RawMessage, error) {
	return nil, known("connection_retired", "原生图像主动入口已退役")
}
func (*Driver) ExecuteObserved(context.Context, protocol.Execution, catalog.Connection, execution.Emit, modeldelivery.Observer) (json.RawMessage, error) {
	return nil, known("connection_retired", "原生图像主动入口已退役")
}
func known(code, message string) error { return &execution.OutcomeError{Code: code, Message: message} }
func unknown(code, message string) error {
	return &execution.OutcomeError{Code: code, Message: message, Uncertain: true}
}
