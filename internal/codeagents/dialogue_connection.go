package codeagents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/protocol"
)

// DialogueSelection is a user's model choice, never an executable or deployment
// setting. The configured connection is resolved by the owning runtime.
type DialogueSelection struct {
	AgentID, Model                                            string
	ReasoningEffort, ModelVariant, HarnessEffort, ServiceTier *string
}

func (s DialogueSelection) frozen() DialogueSelection {
	copyValue := func(v *string) *string {
		if v == nil {
			return nil
		}
		value := *v
		return &value
	}
	s.ReasoningEffort = copyValue(s.ReasoningEffort)
	s.ModelVariant = copyValue(s.ModelVariant)
	s.HarnessEffort = copyValue(s.HarnessEffort)
	s.ServiceTier = copyValue(s.ServiceTier)
	return s
}

type dialogueEngine interface {
	DialogueAvailable() bool
	RunDialogue(context.Context, DialoguePlan, DialogueCallbacks) (DialogueOutcome, error)
}

// DialogueConnection has no serializable fields. A browser cannot manufacture
// it or choose the executable/runtime directory held by the deployment owner.
type DialogueConnection struct {
	runtime               *Runtime
	engine                dialogueEngine
	policy                string
	selection             DialogueSelection
	executable, signature string
}

func selectedPolicy(settings map[string]json.RawMessage, agent string) (string, error) {
	prefix := agent
	if agent == "claude-code" {
		prefix = "claude"
	}
	keys := []string{"fpl_code_agents_" + prefix + "_enabled", "fpl_code_agents_" + prefix + "_executable", "fpl_acceptance_" + prefix + "_executable"}
	if agent == "codex" {
		keys = append(keys, "fpl_interview_codex_enabled", "fpl_interview_codex_executable")
	}
	selected := map[string]json.RawMessage{}
	for _, key := range keys {
		if value, ok := settings[key]; ok {
			selected[key] = value
		}
	}
	raw, err := jsonio.PythonJSON(selected)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func connectionSignature(agent, executable string) (string, error) {
	// Original execution_signature uses json.dumps(sort_keys=True), including
	// ASCII escaping and default spaces, rather than compact UTF-8 JSON.
	raw, err := jsonio.PythonJSONASCII(map[string]string{"kind": agent, "executable": executable, "protocol": "acp-v1"})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func validateDialogueOptions(choice DialogueSelection, item protocol.CodeAgent) error {
	concrete := choice.Model != "" && choice.Model != "default"
	var model *protocol.AgentModelOption
	modelName := choice.Model
	if choice.AgentID == "claude-code" {
		modelName = strings.TrimSuffix(modelName, "[1m]")
	}
	for _, candidate := range item.Models {
		if candidate.ID == modelName {
			v := candidate
			model = &v
		}
	}
	if choice.ReasoningEffort != nil {
		if !slices.Contains([]string{"codex", "claude-code", "pi"}, choice.AgentID) || !concrete || model == nil || !slices.Contains(model.ReasoningEfforts, *choice.ReasoningEffort) {
			return fault.New(422, "reasoning_unavailable", "所选 Agent 或模型不支持此推理强度")
		}
	}
	if choice.ModelVariant != nil {
		if choice.AgentID != "opencode" || !concrete || model == nil || !slices.ContainsFunc(model.Variants, func(v protocol.AgentNamedOption) bool { return v.ID == *choice.ModelVariant }) {
			return fault.New(422, "model_option_unavailable", "模型变体不在当前连接的可用选项中")
		}
	}
	if choice.HarnessEffort != nil {
		if choice.AgentID != "dsh" || !concrete || item.HarnessOptionsModel == nil || *item.HarnessOptionsModel != choice.Model || !slices.ContainsFunc(item.HarnessEfforts, func(v protocol.AgentNamedOption) bool { return v.ID == *choice.HarnessEffort }) {
			return fault.New(422, "model_option_unavailable", "所选 Harness 模型不支持此强度")
		}
	}
	if choice.ServiceTier != nil {
		if choice.AgentID != "codex" || !concrete || model == nil || !model.FastAvailable || *choice.ServiceTier != "fast" {
			return fault.New(422, "model_option_unavailable", "当前模型或登录不支持快速档位")
		}
	}
	return nil
}

// ResolveDialogue probes actual enabled deployment settings outside a business
// transaction. Unavailable model options never silently fall back to defaults.
func (r *Runtime) ResolveDialogue(ctx context.Context, choice DialogueSelection, authorize func(context.Context) error) (DialogueConnection, error) {
	choice = choice.frozen()
	if authorize == nil {
		return DialogueConnection{}, fault.New(403, "forbidden", "运行身份端口未连接")
	}
	if err := authorize(ctx); err != nil {
		return DialogueConnection{}, err
	}
	if !slices.ContainsFunc(Definitions(), func(d Definition) bool { return d.ID == choice.AgentID }) || utf8.RuneCountInString(choice.Model) > 160 {
		return DialogueConnection{}, fault.New(422, "validation", "Agent 或模型标识无效")
	}
	engine, ok := r.probe.(dialogueEngine)
	if !ok || !engine.DialogueAvailable() {
		return DialogueConnection{}, unavailableError()
	}
	config, err := r.Snapshot()
	if err != nil {
		return DialogueConnection{}, err
	}
	policy, err := selectedPolicy(config.Settings, choice.AgentID)
	if err != nil {
		return DialogueConnection{}, err
	}
	harness := ""
	if choice.AgentID == "dsh" {
		harness = choice.Model
	}
	catalog, err := r.probe.Catalog(ctx, config.Settings, r.root, harness, false, true)
	if err != nil {
		return DialogueConnection{}, err
	}
	var selected *protocol.CodeAgent
	for _, item := range catalog.Items {
		if item.ID != choice.AgentID {
			continue
		}
		if selected != nil {
			return DialogueConnection{}, unavailableError()
		}
		value := item
		selected = &value
	}
	if selected == nil || !selected.Enabled || !selected.Available || selected.Status != "ready" {
		return DialogueConnection{}, fault.New(409, "agent_unavailable", "Agent 连接尚未就绪，请核对启用、安装与专用登录")
	}
	if err = validateDialogueOptions(choice, *selected); err != nil {
		return DialogueConnection{}, err
	}
	info, err := os.Stat(selected.Executable)
	if !filepath.IsAbs(selected.Executable) || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return DialogueConnection{}, unavailableError()
	}
	signature, err := connectionSignature(choice.AgentID, selected.Executable)
	if err != nil {
		return DialogueConnection{}, err
	}
	resolved := DialogueConnection{runtime: r, engine: engine, policy: policy, selection: choice, executable: selected.Executable, signature: signature}
	if err = resolved.Recheck(ctx, authorize); err != nil {
		return DialogueConnection{}, err
	}
	return resolved, nil
}

func (c DialogueConnection) Signature() string { return c.signature }

// Recheck runs after slow preparation and again before starting a native child.
// A changed deployment requires fresh resolution, never an automatic retry.
func (c DialogueConnection) Recheck(ctx context.Context, authorize func(context.Context) error) error {
	if c.runtime == nil || c.engine == nil || c.signature == "" {
		return unavailableError()
	}
	if authorize == nil {
		return fault.New(403, "forbidden", "运行身份端口未连接")
	}
	if err := authorize(ctx); err != nil {
		return err
	}
	current, err := c.runtime.Snapshot()
	if err != nil {
		return err
	}
	policy, err := selectedPolicy(current.Settings, c.selection.AgentID)
	if err != nil {
		return err
	}
	if policy != c.policy {
		return fault.New(409, "connection_changed", "Agent 部署连接已改变，请重新核对后运行")
	}
	return ctx.Err()
}

func (c DialogueConnection) Execute(ctx context.Context, prompt string, images []string, imageGeneration bool, callbacks DialogueCallbacks, authorize func(context.Context) error) (DialogueOutcome, error) {
	if err := c.Recheck(ctx, authorize); err != nil {
		return DialogueOutcome{}, err
	}
	choice := c.selection
	if heartbeat := callbacks.Heartbeat; heartbeat != nil {
		callbacks.Heartbeat = func(ctx context.Context) error {
			if err := c.Recheck(ctx, authorize); err != nil {
				return err
			}
			return heartbeat(ctx)
		}
	}
	return c.engine.RunDialogue(ctx, DialoguePlan{RuntimePath: c.runtime.root, AgentID: choice.AgentID, Executable: c.executable, Model: choice.Model, Prompt: prompt, ReasoningEffort: choice.ReasoningEffort, ModelVariant: choice.ModelVariant, HarnessEffort: choice.HarnessEffort, ServiceTier: choice.ServiceTier, ImageAttachments: images, ImageGeneration: imageGeneration}, callbacks)
}
