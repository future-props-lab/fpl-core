package codeagents

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Test peer only: real SDK/stdio and sandbox, with no model or credentials.
const acpFixturePrelude = `import json,os,socket,sys,time
session='fixture-session'
config={}
options=[{'id':'model','type':'select','category':'model','name':'Model','currentValue':'fixture-model','options':[{'value':'fixture-model','name':'Fixture'}]}]
def send(value): print(json.dumps(value),flush=True)
def reply(req,value): send({'jsonrpc':'2.0','id':req['id'],'result':value})
def chunk(text):send({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':session,'update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':text}}}})
def tool(name,arguments):
    env={p['name']:p['value'] for p in config['mcpServers'][0]['env']}
    with socket.socket(socket.AF_UNIX,socket.SOCK_STREAM) as c:
        c.connect(env['FPL_TOOL_SOCKET']);c.sendall(json.dumps({'token':env['FPL_TOOL_TOKEN'],'name':name,'arguments':arguments}).encode()+b'\n')
        with c.makefile('rb') as stream:return json.loads(stream.readline())
for line in sys.stdin:
    req=json.loads(line);method=req['method'];params=req.get('params',{})
    if method=='initialize':reply(req,{'protocolVersion':1,'agentCapabilities':{}})
    elif method=='session/new':config=params;reply(req,{'sessionId':session,'configOptions':options})
    elif method=='session/set_config_option':
        for option in options:
            if option['id']==params['configId']:option['currentValue']=params['value']
        reply(req,{'configOptions':options})
    elif method=='session/close':reply(req,{})
`

func writeACP(t *testing.T, p ProcessProbe, root, body string) string {
	t.Helper()
	path := filepath.Join(root, "synthetic-acp")
	if e := os.WriteFile(path, []byte(fmt.Sprintf("#!%s\n", p.Python)+acpFixturePrelude+body), 0700); e != nil {
		t.Fatal(e)
	}
	return path
}
