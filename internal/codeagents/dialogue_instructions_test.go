package codeagents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
)

func TestRealDialogueDeliversOwnedInstructionAndPersistsNativeAcknowledgement(t *testing.T) {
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
	cli := filepath.Join(runtime.root, "fake-instruction-claude")
	script := fmt.Sprintf(`#!%s
import json,sys
initial=json.loads(sys.stdin.readline())
assert initial['type']=='user'
print(json.dumps({'type':'system','subtype':'init'}),flush=True)
interrupt=json.loads(sys.stdin.readline())
assert interrupt['type']=='control_request' and interrupt['request']['subtype']=='interrupt'
print(json.dumps({'type':'result','subtype':'error_during_execution'}),flush=True)
extra=json.loads(sys.stdin.readline())
assert extra['type']=='user' and '追加 中文' in extra['message']['content']
print(json.dumps(extra),flush=True)
print(json.dumps({'type':'stream_event','event':{'delta':{'type':'text_delta','text':'synthetic reply after instruction'}}}),flush=True)
print(json.dumps({'type':'result','subtype':'success','user_message_uuids':[extra['uuid']]}),flush=True)
`, p.Python)
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := assistant.Create(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, err := s.Records("synthetic-owner", "synthetic-owner")
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owned, run, err := r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"claude-code","codex_image_generation":false}`), strings.Repeat("a", 64), "private-instruction-boot")
	if err != nil {
		t.Fatal(err)
	}
	var runID struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal(run.Run, &runID); err != nil {
		t.Fatal(err)
	}
	var submitted atomic.Bool
	var acknowledged atomic.Int32
	callbacks := DialogueCallbacks{
		Event: func(ctx context.Context, raw json.RawMessage) error { _, err := owned.Append(ctx, raw); return err },
		Tool: func(context.Context, string, json.RawMessage) (DialogueToolResult, error) {
			return DialogueToolResult{}, fmt.Errorf("unexpected synthetic tool")
		},
		Heartbeat: owned.Heartbeat,
		ClaimInstruction: func(ctx context.Context, ready bool) (json.RawMessage, error) {
			claim, err := owned.ClaimInstruction(ctx, ready)
			if err != nil {
				return nil, err
			}
			if ready && submitted.CompareAndSwap(false, true) {
				_, err = r.AddInstruction(ctx, c.ID, runID.ID, json.RawMessage(`{"request_id":"synthetic-extra","expected_revision":0,"text":"追加 中文"}`))
				if err != nil {
					return nil, err
				}
				return owned.ClaimInstruction(ctx, true)
			}
			return claim, nil
		},
		InstructionReceipt: func(ctx context.Context, raw json.RawMessage) error {
			if strings.Contains(string(raw), `"accepted"`) {
				acknowledged.Add(1)
			}
			return owned.SettleInstruction(ctx, raw)
		},
	}
	outcome, err := p.RunDialogue(ctx, DialoguePlan{RuntimePath: runtime.root, AgentID: "claude-code", Executable: cli, Prompt: "synthetic instruction proof"}, callbacks)
	if err != nil || outcome.Status != "completed" || !submitted.Load() || acknowledged.Load() != 1 {
		t.Fatal("native instruction handshake", outcome, submitted.Load(), acknowledged.Load(), err)
	}
	detail, err := owned.Finish(ctx, "completed", nil)
	if err != nil || detail.CanReceive || len(detail.Instructions) != 1 || !strings.Contains(string(detail.Instructions[0]), `"status":"accepted"`) {
		t.Fatal("native receipt not persisted", detail, err)
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Messages) != 2 || conversation.Messages[0].Content != "追加 中文" || conversation.Messages[0].Status != "accepted" || conversation.Messages[1].Content != "synthetic reply after instruction" {
		t.Fatal(conversation, err)
	}
}
