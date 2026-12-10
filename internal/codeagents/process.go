package codeagents

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type ProcessProbe struct{ Python, Script, ToolDirectory string }

func (p ProcessProbe) Available() bool {
	if !filepath.IsAbs(p.Python) || !filepath.IsAbs(p.Script) {
		return false
	}
	python, err := os.Stat(p.Python)
	if err != nil || !python.Mode().IsRegular() || python.Mode().Perm()&0111 == 0 {
		return false
	}
	script, err := os.Lstat(p.Script)
	if err != nil || !script.Mode().IsRegular() {
		return false
	}
	supervisor, err := os.Lstat(filepath.Join(filepath.Dir(p.Script), "supervisor.py"))
	return err == nil && supervisor.Mode().IsRegular()
}
func probeEnvironment() []string {
	allowed := map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "LANG": true, "LC_ALL": true, "TMPDIR": true, "CODEX_HOME": true, "CLAUDE_CONFIG_DIR": true, "DSH_HOME": true, "PI_CODING_AGENT_DIR": true, "XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true, "HTTPS_PROXY": true, "HTTP_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true}
	out := []string{"PYTHONUNBUFFERED=1", "PYTHONDONTWRITEBYTECODE=1"}
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if ok && allowed[name] {
			out = append(out, entry)
		}
	}
	return out
}
func (p ProcessProbe) Catalog(ctx context.Context, settings map[string]json.RawMessage, root, harness string, probeDisabled, models bool) (protocol.CodeAgentCatalog, error) {
	var out protocol.CodeAgentCatalog
	if !p.Available() {
		return out, unavailableError()
	}
	if err := checkSettings(settings); err != nil {
		return out, err
	}
	input, err := json.Marshal(map[string]any{"schema_version": 1, "operation": "catalog", "runtime_path": root, "settings": settings, "harness_model": nullableModel(harness), "can_probe_disabled": probeDisabled, "discover_models": models})
	if err != nil || len(input) > 256<<10 {
		return out, unavailableError()
	}
	result, err := process.Run(ctx, process.Options{Executable: p.Python, Args: []string{"-I", p.Script}, Input: bytes.NewReader(input), Env: probeEnvironment(), Dir: root, MaxStdout: 8 << 20, Timeout: 28 * time.Second})
	if err != nil || result.ExitCode != 0 {
		return out, unavailableError()
	}
	var envelope struct {
		Schema int                       `json:"schema_version"`
		Result protocol.CodeAgentCatalog `json:"result"`
		Error  string                    `json:"error"`
	}
	d := json.NewDecoder(bytes.NewReader(result.Output))
	d.DisallowUnknownFields()
	if d.Decode(&envelope) != nil || envelope.Schema != 1 || envelope.Error != "" {
		return out, unavailableError()
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return out, unavailableError()
	}
	out = envelope.Result
	defs := Definitions()
	if len(out.Items) != len(defs) {
		return protocol.CodeAgentCatalog{}, unavailableError()
	}
	for i, item := range out.Items {
		if item.ID != defs[i].ID || item.Name != defs[i].Name || utf8.RuneCountInString(item.Executable) > 4096 || utf8.RuneCountInString(item.Message) > 4000 || len(item.Models) > 500 || len(item.HarnessEfforts) > 100 {
			return protocol.CodeAgentCatalog{}, unavailableError()
		}
		if item.Models == nil {
			out.Items[i].Models = []protocol.AgentModelOption{}
		}
		if item.HarnessEfforts == nil {
			out.Items[i].HarnessEfforts = []protocol.AgentNamedOption{}
		}
		for j, model := range item.Models {
			if utf8.RuneCountInString(model.ID) > 160 || utf8.RuneCountInString(model.Label) > 160 || len(model.Variants) > 100 {
				return protocol.CodeAgentCatalog{}, unavailableError()
			}
			if model.ReasoningEfforts == nil {
				out.Items[i].Models[j].ReasoningEfforts = []string{}
			}
			if model.Variants == nil {
				out.Items[i].Models[j].Variants = []protocol.AgentNamedOption{}
			}
		}
	}
	return out, nil
}
func nullableModel(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func unavailableError() error {
	return fault.New(503, "agent_runtime_unavailable", "本机 CLI 适配器不可用，没有执行模型请求")
}
