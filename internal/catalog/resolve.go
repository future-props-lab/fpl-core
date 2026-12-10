package catalog

import (
	"context"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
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
		// Native local requests name a definition explicitly. Resolve only an
		// enabled, unambiguous local match; a different default must not replace
		// that definition or introduce a supplier credential.
		if r.Kind == "local" && r.Model != "" {
			matches := 0
			candidate := ""
			for _, p := range all {
				if !p.Enabled || !strings.HasPrefix(p.Kind, "local_") {
					continue
				}
				for _, m := range p.Models {
					if m.Enabled && m.Slug == r.Model && slices.Contains(m.Capabilities, r.Capability) {
						matches++
						candidate = p.ID
					}
				}
			}
			if matches != 1 {
				return Connection{}, fault.New(422, "local_model_unavailable", "本地模型定义不存在、已停用或对应多个连接")
			}
			r.ConnectionID = candidate
		}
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
		if RetiredKind(p.Kind) {
			return Connection{}, fault.New(410, "connection_retired", "此模型接入已退役，请配置兼容协议服务；历史记录与模型文件保留")
		}
		if !p.Enabled {
			return Connection{}, fault.New(422, "connection_disabled", "模型连接已停用")
		}
		for _, m := range p.Models {
			if m.Slug == r.Model && m.Enabled && slices.Contains(m.Capabilities, r.Capability) {
				if p.Kind == "a2a" {
					r.Kind = "agent"
				}
				reference := credentialReference(p.ID)
				if strings.HasPrefix(p.Kind, "local_") {
					reference = ""
				}
				return Connection{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, CredentialRef: reference, Enabled: true}, nil
			}
		}
		return Connection{}, fault.New(422, "model_unavailable", "请选择支持此能力的模型")
	}
	return Connection{}, fault.New(422, "connection_unavailable", "请选择有效的模型连接")
}
