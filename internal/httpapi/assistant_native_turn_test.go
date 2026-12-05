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
args=sys.argv[1:]
if args==['--version']: print('claude 2.1.259');sys.exit(0)
if args==['auth','status']:sys.exit(0)
if args==['--help']:print('--effort');sys.exit(0)
message=json.loads(sys.stdin.readline())
assert message['type']=='user'
config=json.loads(sys.argv[sys.argv.index('--mcp-config')+1])['mcpServers']['fpl']['env']
def tool(name,arguments):
    with socket.socket(socket.AF_UNIX,socket.SOCK_STREAM) as c:
        c.connect(config['FPL_TOOL_SOCKET'])
        c.sendall(json.dumps({'token':config['FPL_TOOL_TOKEN'],'name':name,'arguments':arguments}).encode()+b'\n')
        with c.makefile('rb') as s:return json.loads(s.readline())
files=tool('files',{})
assert files['result'][0]['name']=='note.txt',files
content=tool('read_file',{'kind':'scripts','name':'note.txt'})
assert content['result']['content']=='真实文件正文',content
print(json.dumps({'type':'system','subtype':'init'}),flush=True)
print(json.dumps({'type':'stream_event','event':{'delta':{'type':'text_delta','text':'HTTP→Go→Python→工具→持久正文'}}}),flush=True)
print(json.dumps({'type':'result','subtype':'success','usage':{'input_tokens':2,'output_tokens':3}}),flush=True)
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
	config.Settings["fpl_code_agents_claude_executable"], _ = json.Marshal(cli)
	if err = privatefile.JSON(filepath.Join(root, "agent-runtime", "config.json"), config); err != nil {
		t.Fatal(err)
	}
	if err = agents.Enable(context.Background(), "claude-code", func(context.Context) error { return nil }); err != nil {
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
	w := request(t, h, "POST", "/v1/amadeus/conversations/"+conversation.ID+"/runs", `{"agent_id":"claude-code","codex_image_generation":false}`, &owner, b.Identity.Origin)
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
