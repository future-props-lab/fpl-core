package client

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Catalog methods preserve the provider's public DTO without exposing its
// internal storage types or credentials. Account scope comes from the original
// application audience session, not from a caller-supplied owner field.
func (c *Client) ModelCatalog(ctx context.Context, session string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "model.catalog", struct{}{}, &out)
	return out, err
}
func (c *Client) ModelCategories(ctx context.Context, session string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "model.categories", struct{}{}, &out)
	return out, err
}
func (c *Client) MutateModelCatalog(ctx context.Context, session string, input protocol.CatalogMutation) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "model.catalog.mutate", input, &out)
	return out, err
}
func (c *Client) SaveModelDefaults(ctx context.Context, session string, input protocol.CatalogDefaults) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "model.catalog.defaults", input, &out)
	return out, err
}
