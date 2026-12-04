package catalog

import (
	"context"
	"slices"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
)

func (c Catalog) Resolve(ctx context.Context, r *protocol.Execution) (Connection, error) {
	d, _, err := c.Saved(ctx)
	if err != nil {
		return Connection{}, err
	}
	all := d.Providers
	if c.Native != nil {
		native, err := c.Native(ctx)
		if err != nil {
			return Connection{}, err
		}
		all = append(all, native...)
	}
	if r.ConnectionID == "" {
		id := d.Defaults[r.Capability]
		for _, p := range all {
			for _, m := range p.Models {
				if id != "" && m.ID == id {
					r.ConnectionID = p.ID
					r.Model = m.Slug
				}
			}
		}
	}
	for _, p := range all {
		if p.ID != r.ConnectionID {
			continue
		}
		if !p.Enabled {
			return Connection{}, fault.New(422, "connection_disabled", "模型连接已停用")
		}
		for _, m := range p.Models {
			if m.Slug == r.Model && m.Enabled && slices.Contains(m.Capabilities, r.Capability) {
				return Connection{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, CredentialRef: credentialReference(p.ID), Enabled: true}, nil
			}
		}
		return Connection{}, fault.New(422, "model_unavailable", "请选择支持此能力的模型")
	}
	return Connection{}, fault.New(422, "connection_unavailable", "请选择有效的模型连接")
}
