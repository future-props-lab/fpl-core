package assistant

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

//go:embed script-contracts.json
var scriptContractData []byte
var scriptContracts = sync.OnceValue(func() *contract.Bundle {
	value, err := contract.New(scriptContractData)
	if err != nil {
		panic(err)
	}
	return value
})

// PrepareScript verifies original ScriptScope arguments and freezes the approved
// bytes. Only this owned account chooses Workspace; it is not an action argument.
func (o OwnedAction) PrepareScript(ctx context.Context) (protocol.AssistantScriptPlan, error) {
	var out protocol.AssistantScriptPlan
	if o.tool != "run_script" {
		return out, fault.New(422, "unsupported_tool", "操作不是脚本运行")
	}
	if err := o.CheckRunning(ctx); err != nil {
		return out, err
	}
	scope, err := json.Marshal(map[string]any{"conversation_id": o.conversation, "action_id": o.id, "script": o.arguments})
	if err != nil {
		return out, err
	}
	if err = scriptContracts().Validate("ScriptScope", scope); err != nil {
		return out, fault.New(422, "invalid_arguments", "批准脚本参数不符合原契约")
	}
	var args struct {
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Command string `json:"command"`
		SHA     string `json:"sha256"`
	}
	if err = json.Unmarshal(o.arguments, &args); err != nil {
		return out, err
	}
	out = protocol.AssistantScriptPlan{Kind: args.Kind, Name: args.Name, Command: args.Command, SHA256: args.SHA}
	if args.Kind == "python" {
		file, fact, err := o.records.OpenFile(ctx, o.conversation, "scripts", args.Name)
		if err != nil {
			return out, err
		}
		defer file.Close()
		if fact.SHA256 != args.SHA {
			return out, fault.New(409, "approval_conflict", "脚本已修改，请重新批准")
		}
		if fact.Bytes > 100000 {
			return out, fault.New(422, "script_too_large", "脚本超过100000字节")
		}
		out.Data, err = io.ReadAll(io.LimitReader(imageInputReader{ctx, file}, 100001))
		if err != nil {
			return out, err
		}
	}
	unlock := o.records.store.lockWorkspace(o.conversation)
	defer unlock()
	if _, err = o.records.get(ctx, o.records.store.db, o.conversation); err != nil {
		return out, err
	}
	relative, err := workspacePath(o.conversation)
	if err != nil {
		return out, err
	}
	directory, err := privatefile.OpenDirectory(o.records.store.root, relative+"/tmp", true)
	if err != nil {
		return out, fault.New(409, "unsafe_path", "会话脚本临时目录不安全")
	}
	directory.Close()
	out.Workspace = filepath.Join(o.records.store.root, filepath.FromSlash(relative))
	if _, err = privatefile.CheckRoot(out.Workspace); err != nil {
		return out, fault.New(409, "unsafe_path", "会话脚本目录不安全")
	}
	if err = o.CheckRunning(ctx); err != nil {
		return out, err
	}
	return out, nil
}

// ValidateScriptResult checks the original result DTO at the consumer boundary.
func ValidateScriptResult(raw json.RawMessage) error {
	if err := scriptContracts().Validate("ScriptResult", raw); err != nil {
		return fault.New(503, "operation_unconfirmed", "脚本结果不符合原契约")
	}
	return nil
}
