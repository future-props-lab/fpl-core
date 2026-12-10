package codeagents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type ScriptProcessor interface {
	ScriptAvailable() bool
	RunScript(context.Context, protocol.AssistantScriptPlan, func(context.Context, string) error, func(context.Context) error) (protocol.AssistantScriptResult, error)
}

func (r *Runtime) Scripts() ScriptProcessor {
	p, ok := r.probe.(ScriptProcessor)
	if !ok || !p.ScriptAvailable() {
		return nil
	}
	return p
}
func (p ProcessProbe) ScriptAvailable() bool {
	if runtime.GOOS != "darwin" || !p.Available() {
		return false
	}
	for _, name := range []string{"scripts.py", "script_runner.py", "callbacks.py"} {
		info, err := os.Lstat(filepath.Join(filepath.Dir(p.Script), name))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	info, err := os.Stat("/usr/bin/sandbox-exec")
	return err == nil && info.Mode().IsRegular()
}
func validateScriptPlan(plan protocol.AssistantScriptPlan) error {
	if _, err := privatefile.CheckRoot(plan.Workspace); err != nil {
		return fault.New(409, "unsafe_path", "会话脚本目录不可用")
	}
	var source []byte
	switch plan.Kind {
	case "python":
		if plan.Name == "" || plan.Name == "." || plan.Name == ".." || !utf8.ValidString(plan.Name) || utf8.RuneCountInString(plan.Name) > 200 || strings.ContainsAny(plan.Name, "/\\\x00") || len(plan.Data) > 100000 || plan.Command != "" {
			return fault.New(422, "invalid_arguments", "批准脚本参数无效或超过100000字节")
		}
		source = plan.Data
	case "shell":
		if plan.Command == "" || !utf8.ValidString(plan.Command) || utf8.RuneCountInString(plan.Command) > 20000 || len(plan.Data) != 0 || plan.Name != "" {
			return fault.New(422, "invalid_arguments", "批准命令参数无效")
		}
		source = []byte(plan.Command)
	default:
		return fault.New(422, "invalid_arguments", "脚本类型无效")
	}
	hash := sha256.Sum256(source)
	if hex.EncodeToString(hash[:]) != plan.SHA256 {
		return fault.New(409, "approval_conflict", "脚本或命令已改变，请重新批准")
	}
	return nil
}
func (p ProcessProbe) RunScript(ctx context.Context, plan protocol.AssistantScriptPlan, onOutput func(context.Context, string) error, authorize func(context.Context) error) (protocol.AssistantScriptResult, error) {
	out := protocol.AssistantScriptResult{ExitCode: -1}
	if !p.ScriptAvailable() || authorize == nil {
		return out, fault.New(503, "action_unavailable", "脚本沙箱执行器未连接")
	}
	// Tool deployment is provider configuration, never an approved script field.
	plan.ToolDirectory = p.ToolDirectory
	if plan.ToolDirectory != "" {
		real, err := filepath.EvalSymlinks(plan.ToolDirectory)
		info, statErr := os.Stat(plan.ToolDirectory)
		if err != nil || statErr != nil || !filepath.IsAbs(plan.ToolDirectory) || real != plan.ToolDirectory || !info.IsDir() {
			return out, fault.New(503, "action_unavailable", "声明的脚本媒体工具目录不可用")
		}
	}
	if err := validateScriptPlan(plan); err != nil {
		return out, err
	}
	if err := authorize(ctx); err != nil {
		return out, err
	}
	var mu sync.Mutex
	var partial strings.Builder
	var runes int
	bridge, err := newDialogueBridge(ctx, DialogueCallbacks{Heartbeat: authorize, Event: func(ctx context.Context, raw json.RawMessage) error {
		if err := authorize(ctx); err != nil {
			return err
		}
		value, err := callbackInput[struct {
			Text string `json:"text"`
		}](raw)
		if err != nil {
			return err
		}
		n := utf8.RuneCountInString(value.Text)
		if !utf8.ValidString(value.Text) || n > 65536 {
			return fault.New(422, "invalid_output", "脚本输出分段无效")
		}
		mu.Lock()
		if runes+n > 1<<20 {
			mu.Unlock()
			return fault.New(422, "output_limit", "脚本输出超过限制")
		}
		runes += n
		partial.WriteString(value.Text)
		mu.Unlock()
		if onOutput != nil {
			return onOutput(ctx, value.Text)
		}
		return nil
	}})
	if err != nil {
		return out, err
	}
	defer bridge.Close()
	input := struct {
		protocol.AssistantScriptPlan
		Schema    int    `json:"schema_version"`
		Operation string `json:"operation"`
		Socket    string `json:"callback_socket"`
		Token     string `json:"callback_token"`
	}{plan, 1, "script", bridge.path, bridge.token}
	encoded, err := json.Marshal(input)
	if err != nil || len(encoded) > 2<<20 {
		return out, fault.New(422, "invalid_arguments", "脚本输入超过限制")
	}
	result, err := process.Run(ctx, process.Options{Executable: p.Python, Args: []string{"-I", p.Script}, Dir: plan.Workspace, Env: []string{"PATH=/usr/bin:/bin", "LANG=en_US.UTF-8", "PYTHONDONTWRITEBYTECODE=1", "PYTHONUNBUFFERED=1"}, Input: bytes.NewReader(encoded), MaxStdout: 8 << 20, Timeout: 135 * time.Second})
	mu.Lock()
	out.Output = partial.String()
	mu.Unlock()
	if err != nil || result.ExitCode != 0 {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, fault.New(503, "operation_unconfirmed", "脚本执行结果未确认；不会自动重试")
	}
	var envelope struct {
		Schema int             `json:"schema_version"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	decoder := json.NewDecoder(bytes.NewReader(result.Output))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || envelope.Schema != 1 || envelope.Error != "" {
		return out, fault.New(503, "operation_unconfirmed", "脚本回执无效；请核对原工作文件")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return out, fault.New(503, "operation_unconfirmed", "脚本回执未确认")
	}
	var rejection struct {
		Rejected string `json:"rejected"`
	}
	if json.Unmarshal(envelope.Result, &rejection) == nil && rejection.Rejected == "sandbox_unavailable" {
		return out, fault.New(409, "sandbox_unavailable", "macOS脚本沙箱不可用，没有执行脚本")
	}
	var completed protocol.AssistantScriptResult
	d := json.NewDecoder(bytes.NewReader(envelope.Result))
	d.DisallowUnknownFields()
	if d.Decode(&completed) != nil || !utf8.ValidString(completed.Output) || utf8.RuneCountInString(completed.Output) > 1<<20 || completed.ExitCode < -32768 || completed.ExitCode > 32767 {
		return out, fault.New(503, "operation_unconfirmed", "脚本结果超过契约限制")
	}
	return completed, nil
}
