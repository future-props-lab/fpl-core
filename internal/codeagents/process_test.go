package codeagents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func agentEngine(t *testing.T) ProcessProbe {
	t.Helper()
	base, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	p := ProcessProbe{Python: filepath.Join(base, ".runtime/engines/agent/.venv/bin/python"), Script: filepath.Join(base, "engines/agent/engine.py")}
	if !p.Available() {
		t.Skip("dedicated agent engine environment is not installed")
	}
	return p
}
func TestOfficialACPDiscoveryDoesNotGenerateAndDisabledDoesNotLaunch(t *testing.T) {
	p := agentEngine(t)
	r, _ := runtimeFixture(t, p)
	ctx := context.Background()
	config, _ := r.Snapshot()
	rows, e := p.Catalog(ctx, config.Settings, r.root, "", false, true)
	if e != nil || len(rows.Items) != len(Definitions()) {
		t.Fatal(rows, e)
	}
	for _, row := range rows.Items {
		if row.Available || row.Enabled {
			t.Fatal("disabled adapter launched")
		}
	}
	cli := writeACP(t, p, r.root, `    elif method=='session/prompt':sys.exit(98)
`)
	config.Settings["fpl_code_agents_acp_enabled"] = json.RawMessage("true")
	config.Settings["fpl_code_agents_acp_executable"], _ = json.Marshal(cli)
	rows, e = p.Catalog(ctx, config.Settings, r.root, "", false, true)
	if e != nil {
		t.Fatal(e)
	}
	row := rows.Items[len(rows.Items)-1]
	if !row.Available || row.Status != "ready" || len(row.Models) != 1 || row.Models[0].ID != "fixture-model" {
		t.Fatal("ACP discovery failed", row)
	}
	if e = r.save(config); e != nil {
		t.Fatal(e)
	}
	connection, e := r.ResolveDialogue(ctx, DialogueSelection{AgentID: "acp", Model: "fixture-model"}, func(context.Context) error { return nil })
	if e != nil || len(connection.Signature()) != 64 {
		t.Fatal(connection.Signature(), e)
	}
}
func TestMissingCommunityAdapterIsUnavailableBeforeNativeProbe(t *testing.T) {
	p := agentEngine(t)
	r, _ := runtimeFixture(t, p)
	config, _ := r.Snapshot()
	path := filepath.Join(r.root, "never-run")
	os.WriteFile(path, []byte("#!/bin/sh\nexit 97\n"), 0700)
	config.Settings["fpl_code_agents_claude_enabled"] = json.RawMessage("true")
	config.Settings["fpl_code_agents_claude_executable"], _ = json.Marshal(path)
	// An empty PATH and no sibling adapter are deterministic; no installation occurs.
	t.Setenv("PATH", "")
	out, e := p.Catalog(context.Background(), config.Settings, r.root, "", false, true)
	if e != nil {
		t.Fatal(e)
	}
	if out.Items[1].Available || out.Items[1].Status != "probe_failed" {
		t.Fatal("missing adapter claimed ready")
	}
}
