package codeagents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type dialogueProbe struct {
	probeFunc
	execute func(context.Context, DialoguePlan, DialogueCallbacks) (DialogueOutcome, error)
}

func (p dialogueProbe) DialogueAvailable() bool { return true }
func (p dialogueProbe) RunDialogue(ctx context.Context, plan DialoguePlan, callbacks DialogueCallbacks) (DialogueOutcome, error) {
	return p.execute(ctx, plan, callbacks)
}

func TestACPConnectionSignatureHasNewProtocolDomain(t *testing.T) {
	// Evaluated from the frozen execution_signature declaration using AST only.
	got, err := connectionSignature("claude-code", "/private/synthetic/工具/claude")
	if err != nil || got != "7c1700b08520525bf160a29f2a82f79623c1a59787af50d8c897dac11de39869" {
		t.Fatal(got, err)
	}
}

func TestResolvedDialogueFreezesSelectionAndOnlyExecutesConfiguredConnection(t *testing.T) {
	ctx := context.Background()
	var executable, root string
	var got DialoguePlan
	probe := dialogueProbe{probeFunc: probeFunc(func(ctx context.Context, settings map[string]json.RawMessage, path, harness string, disabled, models bool) (protocol.CodeAgentCatalog, error) {
		if path != root || disabled || !models || harness != "" || string(settings["fpl_code_agents_codex_enabled"]) != "true" {
			t.Fatal("probe did not use deployment snapshot")
		}
		return protocol.CodeAgentCatalog{Items: []protocol.CodeAgent{{ID: "codex", Enabled: true, Available: true, Status: "ready", Executable: executable, Models: []protocol.AgentModelOption{{ID: "native-model", ReasoningEfforts: []string{"high"}, FastAvailable: true}}}}}, nil
	}), execute: func(_ context.Context, plan DialoguePlan, _ DialogueCallbacks) (DialogueOutcome, error) {
		got = plan
		return DialogueOutcome{Status: "completed"}, nil
	}}
	r, _ := runtimeFixture(t, probe)
	root = r.root
	executable = filepath.Join(root, "synthetic-cli")
	if err := os.WriteFile(executable, []byte("synthetic executable, never invoked"), 0700); err != nil {
		t.Fatal(err)
	}
	c, _ := r.Snapshot()
	c.Settings["fpl_code_agents_codex_enabled"] = json.RawMessage("true")
	if err := r.save(c); err != nil {
		t.Fatal(err)
	}
	effort, tier := "high", "fast"
	authorized := 0
	authorize := func(context.Context) error { authorized++; return nil }
	connection, err := r.ResolveDialogue(ctx, DialogueSelection{AgentID: "codex", Model: "native-model", ReasoningEffort: &effort, ServiceTier: &tier}, authorize)
	if err != nil || len(connection.Signature()) != 64 {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(connection)
	if err != nil || string(encoded) != "{}" {
		t.Fatal("private plan leaked into JSON", string(encoded), err)
	}
	effort = "ultra"
	tier = "unavailable"
	out, err := connection.Execute(ctx, "synthetic prompt", nil, false, DialogueCallbacks{}, authorize)
	if err != nil || out.Status != "completed" || got.Executable != executable || got.RuntimePath != root || got.AgentID != "codex" || got.Model != "native-model" || *got.ReasoningEffort != "high" || *got.ServiceTier != "fast" || authorized != 3 {
		t.Fatal("selection changed after admission", got, authorized, err)
	}
	if strings.Contains(string(encoded), root) {
		t.Fatal("deployment path exposed")
	}
	c, _ = r.Snapshot()
	c.Settings["fpl_code_agents_pi_enabled"] = json.RawMessage("true")
	if err = r.save(c); err != nil {
		t.Fatal(err)
	}
	if err = connection.Recheck(ctx, authorize); err != nil {
		t.Fatal("another connection's settings invalidated this turn", err)
	}
	c, _ = r.Snapshot()
	c.Settings["fpl_code_agents_codex_enabled"] = json.RawMessage("false")
	if err = r.save(c); err != nil {
		t.Fatal(err)
	}
	got = DialoguePlan{}
	if _, err = connection.Execute(ctx, "stale", nil, false, DialogueCallbacks{}, authorize); err == nil || got.Executable != "" {
		t.Fatal("stale connection launched", got, err)
	}
}

func TestDialogueResolutionRechecksRevocationAndConcurrentDeploymentChanges(t *testing.T) {
	for _, change := range []string{"revoke", "settings"} {
		t.Run(change, func(t *testing.T) {
			var r *Runtime
			var executable string
			calls := 0
			r, _ = runtimeFixture(t, dialogueProbe{probeFunc: probeFunc(func(ctx context.Context, _ map[string]json.RawMessage, _, _ string, _, _ bool) (protocol.CodeAgentCatalog, error) {
				// Reentrant Snapshot/save proves slow probing holds no runtime lock.
				config, err := r.Snapshot()
				if err != nil {
					return protocol.CodeAgentCatalog{}, err
				}
				if change == "settings" {
					config.Settings["fpl_code_agents_claude_enabled"] = json.RawMessage("true")
					if err = r.save(config); err != nil {
						return protocol.CodeAgentCatalog{}, err
					}
				}
				return protocol.CodeAgentCatalog{Items: []protocol.CodeAgent{{ID: "claude-code", Enabled: true, Available: true, Status: "ready", Executable: executable}}}, nil
			}), execute: func(context.Context, DialoguePlan, DialogueCallbacks) (DialogueOutcome, error) {
				t.Fatal("resolution launched CLI")
				return DialogueOutcome{}, nil
			}})
			executable = filepath.Join(r.root, "synthetic-cli")
			os.WriteFile(executable, []byte("not invoked"), 0700)
			_, err := r.ResolveDialogue(context.Background(), DialogueSelection{AgentID: "claude-code"}, func(context.Context) error {
				calls++
				if calls > 1 && change == "revoke" {
					return errors.New("synthetic revoked browser")
				}
				return nil
			})
			if err == nil {
				t.Fatal("stale or revoked resolution succeeded")
			}
		})
	}
}

func TestDialogueConnectionRechecksLiveAuthorizationOnHeartbeat(t *testing.T) {
	var runtime *Runtime
	var executable string
	active := true
	probe := dialogueProbe{probeFunc: probeFunc(func(context.Context, map[string]json.RawMessage, string, string, bool, bool) (protocol.CodeAgentCatalog, error) {
		return protocol.CodeAgentCatalog{Items: []protocol.CodeAgent{{ID: "claude-code", Enabled: true, Available: true, Status: "ready", Executable: executable}}}, nil
	}), execute: func(ctx context.Context, _ DialoguePlan, callbacks DialogueCallbacks) (DialogueOutcome, error) {
		active = false
		return DialogueOutcome{}, callbacks.Heartbeat(ctx)
	}}
	runtime, _ = runtimeFixture(t, probe)
	executable = filepath.Join(runtime.root, "synthetic-cli")
	os.WriteFile(executable, []byte("not invoked"), 0700)
	authorize := func(context.Context) error {
		if !active {
			return errors.New("synthetic authorization ended")
		}
		return nil
	}
	connection, err := runtime.ResolveDialogue(context.Background(), DialogueSelection{AgentID: "claude-code"}, authorize)
	if err != nil {
		t.Fatal(err)
	}
	pulses := 0
	_, err = connection.Execute(context.Background(), "prompt", nil, false, DialogueCallbacks{Heartbeat: func(context.Context) error { pulses++; return nil }}, authorize)
	if err == nil || pulses != 0 {
		t.Fatal("revoked live connection renewed business lease", pulses, err)
	}
}

func TestDialogueOptionsUseCurrentModelMetadataAndAgentBoundary(t *testing.T) {
	ptr := func(v string) *string { return &v }
	base := protocol.CodeAgent{Models: []protocol.AgentModelOption{{ID: "selected", ReasoningEfforts: []string{"high"}, Variants: []protocol.AgentNamedOption{{ID: "variant"}}, FastAvailable: true}}, HarnessOptionsModel: ptr("selected"), HarnessEfforts: []protocol.AgentNamedOption{{ID: "effort"}}}
	for _, row := range []struct {
		selection DialogueSelection
		valid     bool
	}{
		{DialogueSelection{AgentID: "codex", Model: "selected", ReasoningEffort: ptr("high"), ServiceTier: ptr("fast")}, true},
		{DialogueSelection{AgentID: "codex", Model: "selected", ReasoningEffort: ptr("ultra")}, false},
		{DialogueSelection{AgentID: "opencode", Model: "selected", ReasoningEffort: ptr("high")}, false},
		{DialogueSelection{AgentID: "dsh", Model: "selected", ReasoningEffort: ptr("high")}, false},
		{DialogueSelection{AgentID: "codex", Model: "default", ReasoningEffort: ptr("high")}, false},
		{DialogueSelection{AgentID: "opencode", Model: "selected", ModelVariant: ptr("variant")}, true},
		{DialogueSelection{AgentID: "codex", Model: "selected", ModelVariant: ptr("variant")}, false},
		{DialogueSelection{AgentID: "opencode", Model: "selected", ModelVariant: ptr("unknown")}, false},
		{DialogueSelection{AgentID: "dsh", Model: "selected", HarnessEffort: ptr("effort")}, true},
		{DialogueSelection{AgentID: "dsh", Model: "different", HarnessEffort: ptr("effort")}, false},
		{DialogueSelection{AgentID: "claude-code", Model: "selected[1m]", ReasoningEffort: ptr("high")}, true},
		{DialogueSelection{AgentID: "claude-code", Model: "selected", ServiceTier: ptr("fast")}, false},
	} {
		err := validateDialogueOptions(row.selection, base)
		if (err == nil) != row.valid {
			t.Fatal("current model option policy", row.selection, err)
		}
	}
}
