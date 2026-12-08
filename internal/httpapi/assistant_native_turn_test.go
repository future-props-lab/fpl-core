package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistantturn"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// Actual HTTP admission -> Runtime probe/connection -> isolated Python adapter
// -> synthetic CLI -> private tool socket -> original file -> SQL event/message.
// The CLI is deliberately synthetic; no paid model or personal login is used.
func TestAssistantHTTPThroughRealPythonAndSyntheticCLI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac dialogue sandbox")
	}
	base, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	probe := codeagents.ProcessProbe{Python: filepath.Join(base, ".runtime/engines/agent/.venv/bin/python"), Script: filepath.Join(base, "engines/agent/engine.py")}
	if !probe.DialogueAvailable() {
		t.Skip("dedicated agent engine environment is not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	if err = codeagents.Initialize(root, "native-http-test"); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "synthetic-claude-profile")
	os.Mkdir(profile, 0700)
	os.WriteFile(filepath.Join(profile, ".credentials.json"), []byte(`{"synthetic":"not-a-real-credential"}`), 0600)
	t.Setenv("CLAUDE_CONFIG_DIR", profile)
	cli := filepath.Join(root, "synthetic-claude")
	script := fmt.Sprintf(`#!%s
import json,socket,sys
config={}
def send(v):print(json.dumps(v),flush=True)
def reply(req,v):send({'jsonrpc':'2.0','id':req['id'],'result':v})
for line in sys.stdin:
    req=json.loads(line);method=req['method'];p=req.get('params',{})
    if method=='initialize':reply(req,{'protocolVersion':1})
    elif method=='session/new':config=p;reply(req,{'sessionId':'fixture'})
    elif method=='session/prompt':
        env={v['name']:v['value'] for v in config['mcpServers'][0]['env']}
        def tool(name,args):
            with socket.socket(socket.AF_UNIX,socket.SOCK_STREAM) as c:
                c.connect(env['FPL_TOOL_SOCKET']);c.sendall(json.dumps({'token':env['FPL_TOOL_TOKEN'],'name':name,'arguments':args}).encode()+b'\n')
                with c.makefile('rb') as stream:return json.loads(stream.readline())
        assert tool('files',{})['result'][0]['name']=='note.txt'
        assert tool('read_file',{'kind':'scripts','name':'note.txt'})['result']['content']=='真实文件正文'
        send({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'fixture','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'HTTP→Go→Python→工具→持久正文'}}}})
        reply(req,{'stopReason':'end_turn'})
`, probe.Python)
	if err = os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	agents, err := codeagents.Open(root, "native-http-test", probe)
	if err != nil {
		t.Fatal(err)
	}
	config, err := agents.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	config.Settings["fpl_code_agents_acp_executable"], _ = json.Marshal(cli)
	if err = privatefile.JSON(filepath.Join(root, "agent-runtime", "config.json"), config); err != nil {
		t.Fatal(err)
	}
	if err = agents.Enable(context.Background(), "acp", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	b, _, owner := businessFixture(t)
	b.Turns = assistantturn.NewRuntime(agents)
	defer func() {
		if err := b.Turns.Close(); err != nil {
			t.Error(err)
		}
	}()
	tenant, _ := b.Tenants.Open(context.Background(), owner.Account)
	records, _ := assistantRecords(tenant)
	conversation, _ := records.Create(context.Background())
	if _, err = records.WriteFile(context.Background(), conversation.ID, "scripts", "note.txt", strings.NewReader("真实文件正文"), ""); err != nil {
		t.Fatal(err)
	}
	h := turnHandler(t, b)
	w := request(t, h, "POST", "/v1/amadeus/conversations/"+conversation.ID+"/runs", `{"agent_id":"acp","codex_image_generation":false}`, &owner, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	id := turnID(t, w.Body.Bytes())
	awaitTurn(t, records, conversation.ID, id, "completed")
	detail, err := records.Detail(context.Background(), conversation.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Content != "HTTP→Go→Python→工具→持久正文" {
		t.Fatal(detail, err)
	}
}
