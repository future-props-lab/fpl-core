package codeagents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// UpgradeConfiguration converts prior deployment settings once, under the
// owning application's stopped lock. Runtime reads never project old aliases.
func UpgradeConfiguration(root, instance string) error {
	path := filepath.Join(root, "agent-runtime", "config.json")
	raw, err := privatefile.Read(path, 128<<10)
	if err != nil {
		return err
	}
	var c Config
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || c.Schema != 1 || c.Instance != instance || c.Settings == nil {
		return fmt.Errorf("CLI 配置归属或版本无效")
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return fmt.Errorf("CLI 配置格式无效")
	}
	if checkSettings(c.Settings) == nil {
		return nil
	}
	allowed := allowedSettings()
	allowed["fpl_interview_codex_enabled"] = true
	allowed["fpl_interview_codex_executable"] = true
	for _, def := range Definitions() {
		allowed["fpl_acceptance_"+def.Prefix+"_executable"] = true
	}
	for key := range c.Settings {
		if !allowed[key] {
			return fmt.Errorf("CLI 配置含未知字段，未修改")
		}
	}
	next := map[string]json.RawMessage{}
	for _, def := range Definitions() {
		enabledKey, pathKey := "fpl_code_agents_"+def.Prefix+"_enabled", "fpl_code_agents_"+def.Prefix+"_executable"
		enabledRaw, hasEnabled := c.Settings[enabledKey]
		pathRaw, hasPath := c.Settings[pathKey]
		if def.ID == "acp" && !hasEnabled && !hasPath {
			next[enabledKey] = json.RawMessage("false")
			next[pathKey] = json.RawMessage(`""`)
			continue
		}
		if !hasEnabled || !hasPath {
			return fmt.Errorf("CLI 配置不完整，未创建替代设置")
		}
		var configured string
		if json.Unmarshal(pathRaw, &configured) != nil || len(configured) > 4096 {
			return fmt.Errorf("CLI 路径无效")
		}
		paths := map[string]bool{}
		for _, key := range []string{"fpl_acceptance_" + def.Prefix + "_executable", "fpl_interview_codex_executable"} {
			if key == "fpl_interview_codex_executable" && def.ID != "codex" {
				continue
			}
			if value, ok := c.Settings[key]; ok {
				var path string
				if json.Unmarshal(value, &path) != nil || len(path) > 4096 {
					return fmt.Errorf("CLI 来源路径无效")
				}
				if path != "" {
					paths[path] = true
				}
			}
		}
		if configured == "" && len(paths) > 1 {
			return fmt.Errorf("旧 CLI 路径冲突，请明确选择统一路径后升级")
		}
		if configured == "" {
			for path := range paths {
				configured = path
			}
		}
		var enabled bool
		if bytes.Equal(bytes.TrimSpace(enabledRaw), []byte("null")) {
			enabled = len(paths) > 0
			if def.ID == "codex" {
				if value, ok := c.Settings["fpl_interview_codex_enabled"]; ok {
					var prior bool
					if json.Unmarshal(value, &prior) != nil {
						return fmt.Errorf("CLI 来源启用值无效")
					}
					enabled = enabled || prior
				}
			}
		} else if json.Unmarshal(enabledRaw, &enabled) != nil {
			return fmt.Errorf("CLI 启用值无效")
		}
		next[enabledKey], _ = json.Marshal(enabled)
		next[pathKey], _ = json.Marshal(configured)
	}
	c.Settings = next
	c.Revision++
	if err := checkSettings(c.Settings); err != nil {
		return err
	}
	// Retain the exact source and explicit conversion record before publishing.
	archive := filepath.Join(root, "agent-runtime", "config-upgrade-source.json")
	if prior, e := privatefile.Read(archive, 256<<10); e == nil {
		var saved struct {
			Source []byte `json:"source"`
		}
		if json.Unmarshal(prior, &saved) != nil || !bytes.Equal(saved.Source, raw) {
			return fmt.Errorf("CLI 升级来源发生变化，原配置保留")
		}
	} else {
		if !os.IsNotExist(e) {
			return e
		}
		keys := make([]string, 0, len(next))
		for key := range next {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		if err := privatefile.JSON(archive, map[string]any{"version": 1, "instance": instance, "source": raw, "fields": keys}); err != nil {
			return err
		}
	}
	return privatefile.JSON(path, c)
}
