package client

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
)

func (c *Client) ExportModelConfig(ctx context.Context, session string) (modelconfig.Document, error) {
	var out modelconfig.Document
	err := c.call(ctx, session, "model.config.export", struct{}{}, &out)
	return out, err
}

type ModelConfigImportResult struct {
	Catalog json.RawMessage     `json:"catalog"`
	Mapping modelconfig.Mapping `json:"mapping"`
}

func (c *Client) ImportModelConfig(ctx context.Context, session string, in modelconfig.ImportRequest) (ModelConfigImportResult, error) {
	var out ModelConfigImportResult
	err := c.call(ctx, session, "model.config.import", in, &out)
	return out, err
}
