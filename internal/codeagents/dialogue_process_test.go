package codeagents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
)

func TestPrivateDialogueBridgeRejectsUnknownScopeAndDoesNotExposeInternalError(t *testing.T) {
	var calls atomic.Int32
	b, err := newDialogueBridge(context.Background(), DialogueCallbacks{Event: func(context.Context, json.RawMessage) error {
		calls.Add(1)
		return fmt.Errorf("private DSN must not cross boundary")
	}})
	if err != nil {
		t.Fatal(err)
	}
	path := b.path
	call := func(token, operation string) string {
		c, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(time.Second))
		raw, _ := json.Marshal(map[string]any{"token": token, "operation": operation, "arguments": map[string]any{}})
		c.Write(append(raw, '\n'))
		data, _ := io.ReadAll(c)
		return string(data)
	}
	if response := call("wrong-token", "event"); response != "" || calls.Load() != 0 {
		t.Fatal("wrong token reached callback", response, calls.Load())
	}
	if response := call(b.token, "unregistered.operation"); !strings.Contains(response, "callback_unavailable") || calls.Load() != 0 {
		t.Fatal(response, calls.Load())
	}
	if response := call(b.token, "event"); strings.Contains(response, "private DSN") || !strings.Contains(response, "callback_unconfirmed") || calls.Load() != 1 {
		t.Fatal(response, calls.Load())
	}
	b.Close()
	if _, err = os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("callback root remained", err)
	}
}

func TestRealDialogueCancellationReapsOwnedSyntheticCLI(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("native dialogue sandbox targets Mac")
	}
	p := agentEngine(t)
	runtime, _ := runtimeFixture(t, p)
	profile := filepath.Join(runtime.root, "fake-claude-profile")
	os.Mkdir(profile, 0700)
	os.WriteFile(filepath.Join(profile, ".credentials.json"), []byte(`{"synthetic":"not-a-real-credential"}`), 0600)
	t.Setenv("CLAUDE_CONFIG_DIR", profile)
	cli := filepath.Join(runtime.root, "blocking-dialogue-claude")
	cli = writeACP(t, p, runtime.root, `    elif method=='session/prompt':
        chunk(str(os.getpid()))
        while True:time.sleep(.05)
`)

	started := make(chan int, 1)
	callbacks := DialogueCallbacks{
		Event: func(_ context.Context, raw json.RawMessage) error {
			var e struct {
				Kind    string `json:"kind"`
				Payload struct {
					Text string `json:"text"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(raw, &e); err != nil {
				return err
			}
			if e.Kind == "assistant_delta" {
				pid, err := strconv.Atoi(e.Payload.Text)
				if err != nil {
					return err
				}
				select {
				case started <- pid:
				default:
				}
			}
			return nil
		},
		Tool: func(context.Context, string, json.RawMessage) (DialogueToolResult, error) {
			return DialogueToolResult{}, fmt.Errorf("unexpected tool")
		},
		Heartbeat:          func(context.Context) error { return nil },
		ClaimInstruction:   func(context.Context, bool) (json.RawMessage, error) { return nil, nil },
		InstructionReceipt: func(context.Context, json.RawMessage) error { return fmt.Errorf("unexpected receipt") },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.RunDialogue(ctx, DialoguePlan{RuntimePath: runtime.root, AgentID: "acp", Executable: cli, Prompt: "synthetic cancellation proof"}, callbacks)
		done <- err
	}()
	var pid int
	select {
	case pid = <-started:
	case err := <-done:
		t.Fatal("synthetic CLI ended before ready", err)
	case <-time.After(15 * time.Second):
		cancel()
		t.Fatal("synthetic CLI did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancellation returned success")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("dialogue cancellation did not drain")
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatal("owned synthetic CLI survived cancellation", err)
	}
}

func TestRealDialogueAdapterFakeCLIUsesPrivateToolsAndPersistsGoEvents(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("native dialogue sandbox targets Mac")
	}
	p := agentEngine(t)
	runtime, _ := runtimeFixture(t, p)
	profile := filepath.Join(runtime.root, "fake-claude-profile")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, ".credentials.json"), []byte(`{"synthetic":"not-a-real-credential"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", profile)
	forbidden := filepath.Join(t.TempDir(), "not-declared.txt")
	os.WriteFile(forbidden, []byte("synthetic-private-outside"), 0600)
	cli := filepath.Join(runtime.root, "fake-dialogue-claude")
	cli = writeACP(t, p, runtime.root, fmt.Sprintf(`    elif method=='session/prompt':
        try:open(%q).read()
        except PermissionError:pass
        else:sys.exit(94)
        files=tool('files',{})
        assert files['result'][0]['name']=='note.txt'
        chunk('synthetic native reply')
        reply(req,{'stopReason':'end_turn'})
`, forbidden))

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := assistant.Create(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	records, err := store.Records("synthetic-owner", "synthetic-owner")
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := records.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = records.WriteFile(ctx, conversation.ID, "scripts", "note.txt", strings.NewReader("owned work file"), ""); err != nil {
		t.Fatal(err)
	}
	owned, _, err := records.AdmitOwnedRun(ctx, conversation.ID, json.RawMessage(`{"agent_id":"claude-code","codex_image_generation":false}`), strings.Repeat("a", 64), "test-boot")
	if err != nil {
		t.Fatal(err)
	}
	callbacks := DialogueCallbacks{
		Event: func(ctx context.Context, raw json.RawMessage) error { _, err := owned.Append(ctx, raw); return err },
		Tool: func(ctx context.Context, name string, args json.RawMessage) (DialogueToolResult, error) {
			if name != "files" {
				return DialogueToolResult{}, fmt.Errorf("unexpected tool")
			}
			files, err := records.FileList(ctx, conversation.ID)
			raw, _ := json.Marshal(files)
			return DialogueToolResult{Result: raw}, err
		},
		Heartbeat:          owned.Heartbeat,
		ClaimInstruction:   func(context.Context, bool) (json.RawMessage, error) { return nil, nil },
		InstructionReceipt: func(context.Context, json.RawMessage) error { return fmt.Errorf("unexpected instruction") },
	}
	outcome, err := p.RunDialogue(ctx, DialoguePlan{RuntimePath: runtime.root, AgentID: "acp", Executable: cli, Prompt: "synthetic local protocol proof"}, callbacks)
	if err != nil || outcome.Status != "completed" {
		t.Fatal("native fake CLI did not complete", outcome, err)
	}
	detail, err := owned.Finish(ctx, "completed", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(detail.Run), "synthetic native reply") || len(detail.Events) < 3 {
		t.Fatal("native events did not persist", string(detail.Run), len(detail.Events))
	}
	conversationDetail, err := records.Detail(ctx, conversation.ID)
	if err != nil || len(conversationDetail.Messages) != 1 || conversationDetail.Messages[0].Content != "synthetic native reply" {
		t.Fatal(conversationDetail, err)
	}
}
