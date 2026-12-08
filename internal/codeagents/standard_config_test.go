package codeagents

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyAgentSettingsProjectDisabledACPWithoutRewriting(t *testing.T) {
	r, root := runtimeFixture(t, nil)
	c, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	delete(c.Settings, "fpl_code_agents_acp_enabled")
	delete(c.Settings, "fpl_code_agents_acp_executable")
	c.Settings["fpl_code_agents_codex_enabled"] = json.RawMessage("null")
	c.Settings["fpl_code_agents_codex_executable"] = json.RawMessage(`"/private/original-cli"`)
	raw, _ := json.MarshalIndent(c, "", "  ")
	path := filepath.Join(r.root, "config.json")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root, r.instance, nil)
	if err != nil {
		t.Fatal("legacy original account could not open", err)
	}
	current, err := opened.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != c.Revision || string(current.Settings["fpl_code_agents_acp_enabled"]) != "false" || string(current.Settings["fpl_code_agents_acp_executable"]) != `""` || string(current.Settings["fpl_code_agents_codex_enabled"]) != "null" || string(current.Settings["fpl_code_agents_codex_executable"]) != `"/private/original-cli"` {
		t.Fatal("legacy settings changed")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(raw, after) {
		t.Fatal("opening rewrote source config")
	}
	c.Settings["fpl_code_agents_acp_enabled"] = json.RawMessage("true")
	partial, _ := json.Marshal(c)
	os.WriteFile(path, partial, 0600)
	if _, err = Open(root, r.instance, nil); err == nil {
		t.Fatal("partial ACP settings were repaired")
	}
	delete(c.Settings, "fpl_code_agents_acp_enabled")
	delete(c.Settings, "fpl_code_agents_codex_executable")
	partial, _ = json.Marshal(c)
	os.WriteFile(path, partial, 0600)
	if _, err = Open(root, r.instance, nil); err == nil {
		t.Fatal("missing legacy settings were repaired")
	}
}
