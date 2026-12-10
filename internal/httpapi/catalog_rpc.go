package httpapi

import (
	"context"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func catalogRPC(ctx context.Context, t *tenants.Tenant, r rpcRequest) (any, error) {
	switch r.Method {
	case "model.config.export":
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, err
		}
		return t.Catalog.Export(ctx)
	case "model.config.import":
		input, err := rpcParams[modelconfig.ImportRequest](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Catalog.Import(ctx, input)
	case "model.catalog", "model.categories":
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, err
		}
		if r.Method == "model.categories" {
			return map[string]any{"items": catalog.Categories()}, nil
		}
		return t.Catalog.View(ctx)
	case "model.catalog.defaults":
		input, err := rpcParams[protocol.CatalogDefaults](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Catalog.SetDefaults(ctx, input.Defaults, input.Expected)
	default:
		input, err := rpcParams[protocol.CatalogMutation](r.Params)
		if err != nil {
			return nil, err
		}
		mutation, err := rpcParams[catalog.Mutation](input.Input)
		if err != nil {
			return nil, err
		}
		return t.Catalog.Mutate(ctx, input.Entity, input.Action, input.ID, input.Parent, mutation)
	}
}
