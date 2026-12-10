package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestActualApprovedScriptStreamsThroughScopedSDKAndKeepsCompleteResult(t *testing.T) {
	base, _ := filepath.Abs("../..")
	probe := codeagents.ProcessProbe{Python: filepath.Join(base, ".runtime/engines/agent/.venv/bin/python"), Script: filepath.Join(base, "engines/agent/engine.py")}
	if !probe.ScriptAvailable() {
		t.Skip("dedicated native script engine unavailable")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	if err := codeagents.Initialize(root, "script-http-test"); err != nil {
		t.Fatal(err)
	}
	runtime, err := codeagents.Open(root, "script-http-test", probe)
	if err != nil {
		t.Fatal(err)
	}
	b, _, owner := businessFixture(t)
	user, err := b.Identity.Store.CreatePrepared(context.Background(), "script-user", "Ordinary", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	owner.Account = user

	b.Agents = runtime
	b.Actions = assistantaction.New()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = turnHandler(t, b)
	srv.Start()
	defer func() {
		if err := b.Actions.Close(); err != nil {
			t.Error(err)
		}
		srv.Close()
	}()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19391", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	raw, err := sdk.Assistant(ctx, browser.Token, "assistant.create", protocol.AssistantRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var conversation protocol.Conversation
	json.Unmarshal(raw, &conversation)
	source := "from pathlib import Path\nimport time\nprint('stream-first',flush=True)\nwhile not Path('imports/continue.txt').exists():time.sleep(.05)\nPath('outputs').mkdir(exist_ok=True)\nPath('outputs/script-result.txt').write_text('实际批准脚本原件',encoding='utf-8')\nprint('中文-stream-end',flush=True)\n"
	body, _ := json.Marshal(map[string]string{"content": source, "expected_sha256": ""})
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.file-write", protocol.AssistantRequest{ConversationID: conversation.ID, FileKind: "scripts", FileName: "approved.py", Input: body})
	if err != nil {
		t.Fatal(err)
	}
	var file protocol.AssistantWorkFile
	json.Unmarshal(raw, &file)
	propose, _ := json.Marshal(map[string]any{"tool_name": "run_script", "arguments": map[string]string{"kind": "python", "name": "approved.py", "sha256": file.SHA256}})
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.propose", protocol.AssistantRequest{ConversationID: conversation.ID, Input: propose})
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID   string `json:"id"`
		Hash string `json:"arguments_sha256"`
	}
	json.Unmarshal(raw, &action)
	decision, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.Hash})
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.decide", protocol.AssistantRequest{ConversationID: conversation.ID, ActionID: action.ID, Input: decision}); err != nil {
		t.Fatal(err)
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	if response, err := sdk.AssistantActionStream(ctx, plugin.Token, conversation.ID, action.ID); err == nil {
		response.Body.Close()
		t.Fatal("plugin promoted to script executor")
	}
	response, err := sdk.AssistantActionStream(ctx, browser.Token, conversation.ID, action.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatal("wrong stream contract")
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	var progress strings.Builder
	ended := false
	first := false
	for scanner.Scan() {
		var frame struct {
			Type, Text, Message string
			Action              json.RawMessage
		}
		if err = json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		switch frame.Type {
		case "output":
			progress.WriteString(frame.Text)
			if !first {
				first = true
				tenant, _ := b.Tenants.Open(ctx, owner.Account)
				records, _ := assistantRecords(tenant)
				detail, err := records.Detail(ctx, conversation.ID)
				if err != nil || !strings.Contains(string(detail.Actions[0]), `"status":"running"`) {
					t.Fatal("no actual live progress", detail, err)
				}
				if _, err = sdk.ImportAssistantFile(ctx, browser.Token, conversation.ID, "continue.txt", strings.NewReader("release")); err != nil {
					t.Fatal(err)
				}
			}
		case "end":
			var completed struct {
				ID, Status string
				Result     protocol.AssistantScriptResult
			}
			if err = json.Unmarshal(frame.Action, &completed); err != nil || completed.ID != action.ID || completed.Status != "completed" || completed.Result.ExitCode != 0 || completed.Result.Output != "stream-first\n中文-stream-end\n" {
				t.Fatal(string(frame.Action), err)
			}
			ended = true
		case "error":
			t.Fatal(frame.Message)
		default:
			t.Fatal("unknown stream frame")
		}
	}
	if err = scanner.Err(); err != nil || !first || !ended || progress.String() != "stream-first\n中文-stream-end\n" {
		t.Fatal("incomplete script stream", progress.String(), ended, err)
	}
	content, err := sdk.AssistantFileContent(ctx, browser.Token, conversation.ID, "outputs", "script-result.txt")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(content.Body)
	content.Body.Close()
	if err != nil || string(actual) != "实际批准脚本原件" {
		t.Fatal(string(actual), err)
	}
	if response, err = sdk.AssistantActionStream(ctx, browser.Token, conversation.ID, action.ID); err == nil {
		response.Body.Close()
		t.Fatal("completed script replayed")
	}

	// A second approved script remains running until its private action is
	// explicitly cancelled. A plugin cannot signal this browser-owned process.
	cancelSource := "import time\nprint('cancel-ready',flush=True)\nwhile True:time.sleep(.05)\n"
	body, _ = json.Marshal(map[string]string{"content": cancelSource, "expected_sha256": file.SHA256})
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.file-write", protocol.AssistantRequest{ConversationID: conversation.ID, FileKind: "scripts", FileName: "approved.py", Input: body})
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(raw, &file)
	propose, _ = json.Marshal(map[string]any{"tool_name": "run_script", "arguments": map[string]string{"kind": "python", "name": "approved.py", "sha256": file.SHA256}})
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.propose", protocol.AssistantRequest{ConversationID: conversation.ID, Input: propose})
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(raw, &action)
	decision, _ = json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.Hash})
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.decide", protocol.AssistantRequest{ConversationID: conversation.ID, ActionID: action.ID, Input: decision}); err != nil {
		t.Fatal(err)
	}
	response, err = sdk.AssistantActionStream(ctx, browser.Token, conversation.ID, action.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner = bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	if !scanner.Scan() || !strings.Contains(scanner.Text(), "cancel-ready") {
		t.Fatal("cancel fixture has no live output", scanner.Err())
	}
	cancelRequest := protocol.AssistantRequest{ConversationID: conversation.ID, ActionID: action.ID}
	if _, err = sdk.Assistant(ctx, plugin.Token, "assistant.action-cancel", cancelRequest); err == nil {
		t.Fatal("plugin cancelled browser script")
	}
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.action-cancel", cancelRequest)
	if err != nil || !strings.Contains(string(raw), `"status":"unknown"`) || !strings.Contains(string(raw), "cancel-ready") {
		t.Fatal("cancel lost partial outcome", string(raw), err)
	}
	gotEnd := false
	for scanner.Scan() {
		var frame struct {
			Type   string
			Action json.RawMessage
		}
		if err = json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Type == "end" {
			if !strings.Contains(string(frame.Action), `"status":"unknown"`) {
				t.Fatal(string(frame.Action))
			}
			gotEnd = true
		}
	}
	if err = scanner.Err(); err != nil || !gotEnd {
		t.Fatal("cancel did not close stream", err)
	}
	if response, err = sdk.AssistantActionStream(ctx, browser.Token, conversation.ID, action.ID); err == nil {
		response.Body.Close()
		t.Fatal("unknown script automatically replayed")
	}
}
