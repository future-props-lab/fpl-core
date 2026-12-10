package codeagents

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+:/@-]{0,159}$`)

func Unavailable() protocol.CodeAgentCatalog {
	out := protocol.CodeAgentCatalog{Items: []protocol.CodeAgent{}}
	for _, d := range Definitions() {
		out.Items = append(out.Items, protocol.CodeAgent{ID: d.ID, Name: d.Name, Status: "runtime_unavailable", Message: "本机 CLI 执行器不可用", Models: []protocol.AgentModelOption{}, HarnessEfforts: []protocol.AgentNamedOption{}, ModelCatalog: "not_checked"})
	}
	return out
}

// Catalog always returns actual configured/probed states, including disabled
// and unavailable entries; it never fabricates an empty available directory.
func (r *Runtime) Catalog(ctx context.Context, harness string, canEnable, detect bool) (protocol.CodeAgentCatalog, error) {
	if harness != "" && !modelID.MatchString(harness) {
		return protocol.CodeAgentCatalog{}, fault.New(422, "validation", "模型标识无效")
	}
	config, err := r.Snapshot()
	if err != nil {
		return protocol.CodeAgentCatalog{}, err
	}
	if r.probe == nil || !r.probe.Available() {
		return Unavailable(), nil
	}
	// Merely opening a fresh page does not launch an installed personal CLI.
	// Explicit detect may probe disabled connections for an administrator.
	out, err := r.probe.Catalog(ctx, config.Settings, r.root, harness, canEnable && detect, true)
	if err != nil {
		return Unavailable(), nil
	}
	out.CanEnable = canEnable
	if !canEnable {
		for i := range out.Items {
			out.Items[i].Executable = ""
		}
	}
	return out, nil
}

// Enable admits a settings change only after probing the fixed connection.
// Fresh authorization runs after the expensive probe, before the local CAS.
func (r *Runtime) Enable(ctx context.Context, id string, authorize func(context.Context) error) error {
	var definition *Definition
	for _, d := range Definitions() {
		if d.ID == id {
			v := d
			definition = &v
		}
	}
	if definition == nil {
		return fault.New(422, "validation", "未知 CLI 连接")
	}
	if authorize == nil {
		return fault.New(403, "platform_admin_required", "管理员验证端口未连接")
	}
	if err := authorize(ctx); err != nil {
		return err
	}
	c, err := r.Snapshot()
	if err != nil {
		return err
	}
	if r.probe == nil || !r.probe.Available() {
		return fault.New(503, "agent_runtime_unavailable", "本机 CLI 执行器不可用")
	}
	settings := map[string]json.RawMessage{}
	for k, v := range c.Settings {
		settings[k] = v
	}
	settings["fpl_code_agents_"+definition.Prefix+"_enabled"] = json.RawMessage("true")
	out, err := r.probe.Catalog(ctx, settings, r.root, "", false, false)
	if err != nil {
		return err
	}
	ready := false
	executable := ""
	for _, item := range out.Items {
		if item.ID == id {
			ready = item.Available && item.Status == "ready"
			executable = item.Executable
		}
	}
	if !ready {
		return fault.New(409, "connection_unavailable", "CLI 安装、专用登录或配置校验失败")
	}
	if err := authorize(ctx); err != nil {
		return err
	}
	c.Settings["fpl_code_agents_"+definition.Prefix+"_enabled"] = json.RawMessage("true")
	path, _ := json.Marshal(executable)
	c.Settings["fpl_code_agents_"+definition.Prefix+"_executable"] = path
	return r.save(c)
}
