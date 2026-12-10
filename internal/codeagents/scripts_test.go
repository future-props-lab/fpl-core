package codeagents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func scriptPlan(t *testing.T, source string) protocol.AssistantScriptPlan {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	hash := sha256.Sum256([]byte(source))
	return protocol.AssistantScriptPlan{Workspace: root, Kind: "python", Name: "approved.py", Data: []byte(source), SHA256: hex.EncodeToString(hash[:])}
}
func TestActualScriptEngineSandboxPreservesWorkspaceAndDeniesOutsideNetworkAndExec(t *testing.T) {
	p := agentEngine(t)
	if !p.ScriptAvailable() {
		t.Skip("native script engine unavailable")
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	os.WriteFile(outside, []byte("private-external"), 0600)
	source := fmt.Sprintf(`from pathlib import Path
import os,socket,subprocess
from PIL import Image
assert Image.new("RGB",(1,1)).size==(1,1)
assert not os.environ.get('CODEX_HOME') and not os.environ.get('CLAUDE_CONFIG_DIR')
assert not os.environ.get('FPL_TOOL_TOKEN') and not os.environ.get('FPL_TOOL_SOCKET')
try:Path(%q).read_text()
except PermissionError:pass
else:raise RuntimeError('outside file read')
try:Path('skills/fixed.txt').write_text('changed')
except PermissionError:pass
else:raise RuntimeError('Skill modified')
try:
    s=socket.socket();s.connect(('127.0.0.1',9))
except PermissionError:pass
else:raise RuntimeError('network allowed')
try:subprocess.run(['/usr/bin/true'],check=True)
except PermissionError:pass
else:raise RuntimeError('undeclared exec allowed')
Path('outputs').mkdir()
Path('outputs/actual.txt').write_text('脚本原件',encoding='utf-8')
print('真实隔离脚本完成')
`, outside)
	plan := scriptPlan(t, source)
	plan.ToolDirectory = filepath.Dir(outside) // cannot become a caller-selected read grant
	os.Mkdir(filepath.Join(plan.Workspace, "skills"), 0700)
	os.WriteFile(filepath.Join(plan.Workspace, "skills", "fixed.txt"), []byte("immutable"), 0600)
	var progress strings.Builder
	out, err := p.RunScript(context.Background(), plan, func(_ context.Context, text string) error { progress.WriteString(text); return nil }, func(context.Context) error { return nil })
	if err != nil || out.ExitCode != 0 || out.Truncated || out.Output != "真实隔离脚本完成\n" || progress.String() != out.Output {
		t.Fatal(out, progress.String(), err)
	}
	data, err := os.ReadFile(filepath.Join(plan.Workspace, "outputs", "actual.txt"))
	if err != nil || string(data) != "脚本原件" {
		t.Fatal(string(data), err)
	}
	data, _ = os.ReadFile(outside)
	if string(data) != "private-external" {
		t.Fatal("outside changed")
	}
	data, _ = os.ReadFile(filepath.Join(plan.Workspace, "skills", "fixed.txt"))
	if string(data) != "immutable" {
		t.Fatal("Skill changed")
	}
}
func TestActualScriptEngineOverflowReturnsOwnedChildStatusAndBoundedOutput(t *testing.T) {
	p := agentEngine(t)
	if !p.ScriptAvailable() {
		t.Skip("native script engine unavailable")
	}
	plan := scriptPlan(t, "import sys,time\nsys.stdout.write('x'*1200000)\nsys.stdout.flush()\ntime.sleep(10)\n")
	out, err := p.RunScript(context.Background(), plan, nil, func(context.Context) error { return nil })
	if err != nil || !out.Truncated || len(out.Output) != 1<<20 || out.ExitCode != -int(syscall.SIGKILL) {
		t.Fatal("overflow/real child status", out.ExitCode, len(out.Output), out.Truncated, err)
	}
}
func TestActualScriptEngineCancelReapsExactChildAndPreservesPartialOutput(t *testing.T) {
	p := agentEngine(t)
	if !p.ScriptAvailable() {
		t.Skip("native script engine unavailable")
	}
	plan := scriptPlan(t, "import os,time\nprint(os.getpid(),flush=True)\nwhile True:time.sleep(.1)\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan int, 1)
	type result struct {
		out protocol.AssistantScriptResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := p.RunScript(ctx, plan, func(_ context.Context, text string) error {
			pid, err := strconv.Atoi(strings.TrimSpace(text))
			if err != nil {
				return err
			}
			started <- pid
			return nil
		}, func(context.Context) error { return nil })
		done <- result{out, err}
	}()
	var pid int
	select {
	case pid = <-started:
	case <-time.After(8 * time.Second):
		t.Fatal("script never started")
	}
	cancel()
	var got result
	select {
	case got = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not reap child")
	}
	if !errors.Is(got.err, context.Canceled) || !strings.Contains(got.out.Output, strconv.Itoa(pid)) {
		t.Fatal(got)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatal("script child survived cancellation", err)
	}
}
func TestScriptHashAndPlanRejectBeforeLaunching(t *testing.T) {
	p := agentEngine(t)
	plan := scriptPlan(t, "print('not run')")
	plan.SHA256 = strings.Repeat("0", 64)
	if _, err := p.RunScript(context.Background(), plan, nil, func(context.Context) error { return nil }); err == nil {
		t.Fatal("wrong approval hash ran")
	}
	plan = scriptPlan(t, "print('not run')")
	plan.Name = "../escape.py"
	if err := validateScriptPlan(plan); err == nil {
		t.Fatal("unsafe script name")
	}
}

func TestActualScriptShellBuiltinsAndExplicitMediaDeployment(t *testing.T) {
	p := agentEngine(t)
	if !p.ScriptAvailable() {
		t.Skip("native script engine unavailable")
	}
	shell := scriptPlan(t, "")
	shell.Kind = "shell"
	shell.Name = ""
	shell.Data = nil
	shell.Command = "printf 'shell-proof\\n'"
	hash := sha256.Sum256([]byte(shell.Command))
	shell.SHA256 = hex.EncodeToString(hash[:])
	out, err := p.RunScript(context.Background(), shell, nil, func(context.Context) error { return nil })
	if err != nil || out.ExitCode != 0 || out.Output != "shell-proof\n" {
		t.Fatal(out, err)
	}
	if _, err = os.Stat("/opt/homebrew/bin/ffmpeg"); err != nil {
		t.Skip("explicit local ffmpeg deployment is absent")
	}
	media := scriptPlan(t, "import subprocess\nassert b'ffmpeg version' in subprocess.check_output(['ffmpeg','-version'])\nprint('declared-media-proof')\n")
	p.ToolDirectory = "/opt/homebrew/bin"
	out, err = p.RunScript(context.Background(), media, nil, func(context.Context) error { return nil })
	if err != nil || out.ExitCode != 0 || out.Output != "declared-media-proof\n" {
		t.Fatal(out, err)
	}
}

func TestScriptLeaderExitReapsRemainingOwnedGroupBeforeReturning(t *testing.T) {
	p := agentEngine(t)
	if !p.ScriptAvailable() {
		t.Skip("native script engine unavailable")
	}
	plan := scriptPlan(t, "import os,time\nchild=os.fork()\nif child==0:\n    time.sleep(20)\n    os._exit(0)\nprint(child,flush=True)\n")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var child int
	defer func() {
		if child > 0 {
			_ = syscall.Kill(child, syscall.SIGKILL)
		}
	}()
	out, err := p.RunScript(ctx, plan, func(_ context.Context, text string) error {
		pid, parseErr := strconv.Atoi(strings.TrimSpace(text))
		if parseErr != nil {
			return parseErr
		}
		child = pid
		return nil
	}, func(context.Context) error { return nil })
	if err != nil || out.ExitCode != 0 || child == 0 {
		t.Fatal("normal leader exit left group/output open", out.ExitCode, err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			child = 0
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("owned descendant remained after leader exit")
}

func TestDarwinSupervisorOnlyAcceptsConfirmedZombieGroup(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin libproc contract")
	}
	p := agentEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Python, "-c", `import importlib.util,os,subprocess,sys,time
from unittest.mock import patch
spec=importlib.util.spec_from_file_location('owned',sys.argv[1])
module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
process=subprocess.Popen([sys.executable,'-c',"import sys;sys.stdin.read()"],stdin=subprocess.PIPE,start_new_session=True)
try:
    assert not module.darwin_group_is_zombie_only(process.pid), 'live group accepted'
    process.stdin.close()
    os.waitid(os.P_PID,process.pid,os.WEXITED|os.WNOWAIT)
    assert module.darwin_group_is_zombie_only(process.pid), 'owned zombie not recognized'
    with patch('ctypes.CDLL',side_effect=OSError('denied')):
        assert not module.darwin_group_is_zombie_only(process.pid), 'query failure accepted'
finally:
    process.kill();process.wait()
`, filepath.Join(filepath.Dir(p.Script), "supervisor.py"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Darwin group confirmation: %v %s", err, output)
	}
}
