import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

// The use case and wire decoder have no React/HTTP/SQL implementation imports.
// Strip only their type syntax in a subprocess, also on supported Node 22.
function proof(body) {
  const run = spawnSync(
    process.execPath,
    ["--experimental-strip-types", "--input-type=module", "-"],
    {
      cwd: fileURLToPath(new URL("..", import.meta.url)),
      input: `import assert from 'node:assert/strict';
import {readAssistantActionStream} from './web/src/features/assistant/adapters/approvalStream.ts';
import {decideAssistantApproval} from './web/src/features/assistant/application/approval.ts';
import {createAssistantApprovalTransport} from './web/src/features/assistant/adapters/approvalHttp.ts';
${body}`,
      encoding: "utf8",
    },
  );
  assert.equal(run.status, 0, run.stderr || run.stdout);
}

test("action output handles fragmented UTF8 and a final receipt without newline", () =>
  proof(`
const encoder=new TextEncoder();
const bytes=encoder.encode(JSON.stringify({type:'output',text:'真实部分输出\\n'})+'\\n'+JSON.stringify({type:'end',action:{id:'owned-action',status:'completed'}}));
const stream=new ReadableStream({start(c){for(const byte of bytes)c.enqueue(new Uint8Array([byte]));c.close();}});
const chunks=[];
const result=await readAssistantActionStream(stream,text=>chunks.push(text),'owned-action');
assert.equal(chunks.join(''),'真实部分输出\\n');assert.equal(result.status,'completed');
`));

test("missing, foreign and oversized action receipts retain partial output without success", () =>
  proof(`
const encoder=new TextEncoder();
const wire=text=>new ReadableStream({start(c){c.enqueue(encoder.encode(text));c.close();}});
const chunks=[];
await assert.rejects(()=>readAssistantActionStream(wire(JSON.stringify({type:'output',text:'actual partial'})+'\\n'),text=>chunks.push(text),'owned'));
assert.deepEqual(chunks,['actual partial']);
await assert.rejects(()=>readAssistantActionStream(wire(JSON.stringify({type:'end',action:{id:'foreign',status:'completed'}})),()=>{},'owned'));
await assert.rejects(()=>readAssistantActionStream(wire('x'.repeat((8<<20)+1)),()=>{},'owned'));
`));

test("changed approval scope cannot submit an effect through a replacement session", () =>
  proof(`
let current=true,executed=0,accepted=0;
const execution={activeActionRef:{current:null},start(){},append(){},settle(_s,status){assert.equal(status,'approved');}};
const handled=await decideAssistantApproval({allow:true,current:{id:'action',tool_name:'run_script',arguments:{},arguments_sha256:'hash',conversationId:'conversation',runId:'run',status:'pending'},contexts:[],owner:'A',bridge:{publishAmadeusMutation:async()=>{}},isCurrent:()=>current,signal:new AbortController().signal,acceptDetail:()=>accepted++,execution,setError(){},transport:{decide:async()=>{current=false;},execute:async()=>{executed++;},executeScript:async()=>{executed++;},readDetail:async()=>{accepted++;},cancel:async()=>{throw Error('never cancel on selection');}}});
assert.equal(handled,false);assert.equal(executed,0);assert.equal(accepted,0);assert.equal(execution.activeActionRef.current,null);
`));

test("unknown script completion is reconciled once without replay or implicit cancellation", () =>
  proof(`
let calls=0,notifications=0;const output=[];
const execution={activeActionRef:{current:null},start(){},append(_scope,text){output.push(text);},settle(){}};
const handled=await decideAssistantApproval({allow:true,current:{id:'action',tool_name:'run_script',arguments:{},arguments_sha256:'hash',conversationId:'conversation',runId:'run',status:'approved'},contexts:[],owner:'A',bridge:{publishAmadeusMutation:async()=>{notifications++;}},isCurrent:()=>true,signal:new AbortController().signal,acceptDetail(){},execution,setError(){},transport:{decide:async()=>{throw Error('already approved');},execute:async()=>{throw Error('wrong executor');},executeScript:async(_scope,append)=>{calls++;append('actual partial');throw Error('connection lost');},readDetail:async()=>({conversation:{id:'conversation'},actions:[{id:'action',status:'unknown'}]}),cancel:async()=>{throw Error('must remain explicit');}}});
assert.equal(handled,false);assert.equal(calls,1);assert.deepEqual(output,['actual partial']);assert.equal(notifications,0);assert.equal(execution.activeActionRef.current,null);
`));

test("finite approval HTTP adapter binds identities and cancels only the action", () =>
  proof(`
const calls=[];
const http={readJson:async(path,init)=>{calls.push({path,init});return {id:'a/b',status:'unknown',result:{output:'partial'}};},request:async()=>{throw Error('no stream expected');}};
const adapter=createAssistantApprovalTransport(http);
const result=await adapter.cancel({conversationId:'c/d',actionId:'a/b',toolName:'run_script'});
assert.equal(result.status,'unknown');assert.equal(calls.length,1);assert.equal(calls[0].path,'/v1/amadeus/conversations/c%2Fd/actions/a%2Fb/cancel');assert.equal(calls[0].init.method,'POST');assert.ok(!calls[0].path.includes('/runs/'));
`));
