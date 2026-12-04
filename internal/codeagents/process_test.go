package codeagents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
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
func TestRealAdapterDisabledDoesNotLaunchCLIAndReadyUsesOnlyControlCommands(t *testing.T) {
	p := agentEngine(t)
	r, _ := runtimeFixture(t, p)
	ctx := context.Background()
	c, _ := r.Snapshot()
	out, err := p.Catalog(ctx, c.Settings, r.root, "", false, true)
	if err != nil || len(out.Items) != 5 {
		t.Fatal(out, err)
	}
	for _, v := range out.Items {
		if v.Available || v.Enabled || v.Status != "disabled" {
			t.Fatal(v)
		}
	}
	log := filepath.Join(r.root, "fake-commands.jsonl")
	cli := filepath.Join(r.root, "fake-claude")
	source := fmt.Sprintf("#!%s\nimport json,sys\nwith open(%q,'a') as f:f.write(json.dumps(sys.argv[1:])+'\\n')\nif sys.argv[1:]==['--version']:print('claude 2.1.259')\nelif sys.argv[1:]==['auth','status']:pass\nelif sys.argv[1:]==['--help']:print('--effort')\nelse:sys.exit(97)\n", p.Python, log)
	if err = os.WriteFile(cli, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	c.Settings["fpl_code_agents_claude_enabled"] = json.RawMessage("true")
	c.Settings["fpl_code_agents_claude_executable"], _ = json.Marshal(cli)
	out, err = p.Catalog(ctx, c.Settings, r.root, "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	v := out.Items[1]
	if !v.Available || v.Status != "ready" || v.Version != "2.1.259" || len(v.Models) == 0 {
		t.Fatal(v)
	}
	commands, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(commands)), "\n")
	if len(lines) != 3 || lines[0] != `["--version"]` || lines[1] != `["auth", "status"]` || lines[2] != `["--help"]` {
		t.Fatal(string(commands))
	}
	if err = r.save(c); err != nil {
		t.Fatal(err)
	}
	effort := "max"
	connection, err := r.ResolveDialogue(ctx, DialogueSelection{AgentID: "claude-code", Model: "claude-opus-4-6[1m]", ReasoningEffort: &effort}, func(context.Context) error { return nil })
	if err != nil || len(connection.Signature()) != 64 {
		t.Fatal("actual adapter connection resolution", err)
	}
	commands, err = os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(commands)), "\n") {
		if line != `["--version"]` && line != `["auth", "status"]` && line != `["--help"]` {
			t.Fatal("resolution invoked generation", line)
		}
	}
}
func TestRealAdapterCancellationReapsOwnedCLI(t *testing.T) {
	p := agentEngine(t)
	r, _ := runtimeFixture(t, p)
	c, _ := r.Snapshot()
	pidfile := filepath.Join(r.root, "blocking.pid")
	cli := filepath.Join(r.root, "blocking-claude")
	source := fmt.Sprintf("#!%s\nimport os,time\nwith open(%q,'w') as f:f.write(str(os.getpid()))\nwhile True:time.sleep(.05)\n", p.Python, pidfile)
	if err := os.WriteFile(cli, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	c.Settings["fpl_code_agents_claude_enabled"] = json.RawMessage("true")
	c.Settings["fpl_code_agents_claude_executable"], _ = json.Marshal(cli)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := p.Catalog(ctx, c.Settings, r.root, "", false, false); done <- err }()
	var pid int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(pidfile)
		pid, _ = strconv.Atoi(string(data))
		if pid > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		cancel()
		t.Fatal("CLI did not start")
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled catalog succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("adapter cancellation did not drain")
	}
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("owned CLI survived cancelled probe", pid)
}
