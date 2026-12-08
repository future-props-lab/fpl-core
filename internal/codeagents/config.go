// Package codeagents owns Core's shared deployment connection policy. Native
// adapters probe/execute CLIs; identity, settings, work admission and records
// remain in Go and do not enter the isolated adapter process.
package codeagents

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/protocol"
)

type Definition struct{ ID, Name, Prefix string }

func Definitions() []Definition {
	return []Definition{{"codex", "Codex", "codex"}, {"claude-code", "Claude Code", "claude"}, {"opencode", "OpenCode", "opencode"}, {"dsh", "DeepSeek Harness", "dsh"}, {"pi", "Pi", "pi"}, {"acp", "通用 ACP 智能体", "acp"}}
}

type Config struct {
	Schema   int                        `json:"schema_version"`
	Instance string                     `json:"instance"`
	Revision int64                      `json:"revision"`
	Settings map[string]json.RawMessage `json:"settings"`
}
type Probe interface {
	Available() bool
	Catalog(context.Context, map[string]json.RawMessage, string, string, bool, bool) (protocol.CodeAgentCatalog, error)
}
type Runtime struct {
	root, instance string
	mu             sync.Mutex
	probe          Probe
}

func defaultConfig(instance string) Config {
	c := Config{Schema: 1, Instance: instance, Settings: map[string]json.RawMessage{}}
	for _, d := range Definitions() {
		c.Settings["fpl_code_agents_"+d.Prefix+"_enabled"] = json.RawMessage("false")
		c.Settings["fpl_code_agents_"+d.Prefix+"_executable"] = json.RawMessage(`""`)
	}
	return c
}
func allowedSettings() map[string]bool {
	out := map[string]bool{"fpl_interview_codex_enabled": true, "fpl_interview_codex_executable": true}
	for _, d := range Definitions() {
		for _, key := range []string{"fpl_code_agents_" + d.Prefix + "_enabled", "fpl_code_agents_" + d.Prefix + "_executable", "fpl_acceptance_" + d.Prefix + "_executable"} {
			out[key] = true
		}
	}
	return out
}
func checkSettings(settings map[string]json.RawMessage) error {
	if settings == nil {
		return fmt.Errorf("CLI 部署设置缺失")
	}
	allowed := allowedSettings()
	for _, d := range Definitions() {
		for _, suffix := range []string{"_enabled", "_executable"} {
			if _, ok := settings["fpl_code_agents_"+d.Prefix+suffix]; !ok {
				return fmt.Errorf("CLI 部署设置不完整")
			}
		}
	}
	for key, raw := range settings {
		if !allowed[key] {
			return fmt.Errorf("CLI 部署设置字段不归此组件管理")
		}
		if strings.HasSuffix(key, "_enabled") {
			if string(bytes.TrimSpace(raw)) == "null" {
				continue
			}
			var value bool
			if json.Unmarshal(raw, &value) != nil || string(bytes.TrimSpace(raw)) == "null" {
				return fmt.Errorf("CLI 启用设置无效")
			}
		} else {
			var value string
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil || utf8.RuneCountInString(value) > 4096 {
				return fmt.Errorf("CLI 路径设置无效")
			}
		}
	}
	return nil
}
func readConfig(root, instance string) (Config, error) {
	var out Config
	data, err := privatefile.Read(filepath.Join(root, "config.json"), 128<<10)
	if err != nil {
		return out, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&out); err != nil {
		return out, err
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return out, fmt.Errorf("CLI 设置文件格式无效")
	}
	if out.Schema != 1 || out.Instance != instance || out.Revision < 0 {
		return out, fmt.Errorf("CLI 设置归属或版本不匹配")
	}
	// The generic ACP connection was added after schema 1 shipped. Project
	// its disabled defaults only when both new keys are absent; never repair
	// missing legacy settings, partially written ACP settings, or the source file.
	_, hasEnabled := out.Settings["fpl_code_agents_acp_enabled"]
	_, hasExecutable := out.Settings["fpl_code_agents_acp_executable"]
	if out.Settings != nil && !hasEnabled && !hasExecutable {
		out.Settings["fpl_code_agents_acp_enabled"] = json.RawMessage("false")
		out.Settings["fpl_code_agents_acp_executable"] = json.RawMessage(`""`)
	}
	return out, checkSettings(out.Settings)
}

// Initialize is called only during explicit provisioning of a new private root.
func Initialize(root, instance string) error {
	if instance == "" {
		return fmt.Errorf("Core 存储实例缺失")
	}
	if _, err := privatefile.CheckRoot(root); err != nil {
		return err
	}
	dir := filepath.Join(root, "agent-runtime")
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(dir, "profiles"), 0700); err != nil {
		return err
	}
	return privatefile.JSON(filepath.Join(dir, "config.json"), defaultConfig(instance))
}
func Open(root, instance string, probe Probe) (*Runtime, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "agent-runtime")
	if _, err := privatefile.CheckRoot(dir); err != nil {
		return nil, err
	}
	if _, err := privatefile.CheckRoot(filepath.Join(dir, "profiles")); err != nil {
		return nil, err
	}
	if _, err := readConfig(dir, instance); err != nil {
		return nil, err
	}
	return &Runtime{root: dir, instance: instance, probe: probe}, nil
}
func (r *Runtime) Snapshot() (Config, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return readConfig(r.root, r.instance)
}

// Save changes only this component's declared settings and preserves legacy
// enable/null/path fields. A stale probe cannot overwrite a concurrent change.
func (r *Runtime) save(c Config) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, err := readConfig(r.root, r.instance)
	if err != nil {
		return err
	}
	if current.Revision != c.Revision {
		return fault.New(409, "revision_conflict", "CLI 连接设置已经改变，请刷新后重试")
	}
	if current.Revision == 1<<63-1 {
		return fault.New(409, "revision_exhausted", "CLI 连接设置修订已达上限")
	}
	if err = checkSettings(c.Settings); err != nil {
		return err
	}
	c.Revision++
	return privatefile.JSON(filepath.Join(r.root, "config.json"), c)
}
