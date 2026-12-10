package catalog

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c Catalog) ModelReference(ctx context.Context, id string) (*protocol.ModelReference, error) {
	view, err := c.View(ctx)
	if err != nil {
		return nil, err
	}
	for _, provider := range view.Providers {
		for _, model := range provider.Models {
			if model.ID == id {
				return &protocol.ModelReference{Kind: provider.Kind, Model: model.Slug}, nil
			}
		}
	}
	return nil, nil
}

// ResolveModelReference binds only an unambiguous enabled match in the current
// account. A portable hint never imports a credential or silently picks a host.
func (c Catalog) ResolveModelReference(ctx context.Context, reference protocol.ModelReference) (*string, error) {
	if err := reference.Validate(); err != nil {
		return nil, err
	}
	view, err := c.View(ctx)
	if err != nil {
		return nil, err
	}
	var found *string
	for _, provider := range view.Providers {
		if !provider.Enabled || provider.Kind != reference.Kind {
			continue
		}
		for _, model := range provider.Models {
			if model.Enabled && model.Slug == reference.Model {
				if found != nil {
					return nil, nil
				}
				id := model.ID
				found = &id
			}
		}
	}
	return found, nil
}
