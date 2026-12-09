import test from 'node:test';
import assert from 'node:assert/strict';
import {EditorSessionController} from '../packages/js/design/editor-session/src/sessionController.ts';
import {EditorSaveRegistry} from '../packages/js/design/editor-session/src/saveRegistry.ts';
import {bindEditorSessionIdentity,getEditorSessionId,editorSessionIdentity,retireEditorSessionIdentity} from '../packages/js/design/editor-session/src/sessionIdentity.ts';
import {createEditorSessionPort} from '../packages/js/design/editor-session/src/sessionPort.ts';
const deferred=()=>{let resolve;const promise=new Promise(r=>resolve=r);return {promise,resolve};};
function fixture(options={}) {
 const calls=[],changes=[],registry=new EditorSaveRegistry();
 let state={phase:'idle',operation:''},locked=false,n=0,available=true,clean=true,failClose=false;
 const port={inspect:async()=>({supported:available,serviceScope:'service'}),poll:async(input,options)=>{
  calls.push({input:{...input},options});
  if(input.close&&failClose)throw Error('unknown close');
  return {...state};
 }};
 const interaction={prepare(){locked=true;return()=>{locked=false};},settled:async()=>{},verify(){if(!clean)throw Error('unsaved');},clean:()=>clean,dispose(){}};
 const controller=new EditorSessionController({application:'test',port,registry,identity:()=>`lease-${++n}`,interaction,changed:s=>changes.push(s),...options});
 return {controller,registry,calls,changes,port,setState:s=>state=s,setSupported:s=>available=s,setClean:s=>clean=s,setFailClose:s=>failClose=s,locked:()=>locked};
}
test('waits for real persistence; successful acknowledgement retains lock until blocked/resume',async()=>{
 const f=fixture(),saving=deferred();f.registry.register(()=>saving.promise);
 try {
  await f.controller.tick();f.setState({phase:'saving',operation:'one'});
  const flight=f.controller.tick();await Promise.resolve();assert(!f.calls.some(c=>c.input.saved));
  saving.resolve();await flight;assert.equal(f.calls.at(-1).input.saved,true);assert(f.locked());
  f.setState({phase:'blocked',operation:'one'});await f.controller.tick();assert(!f.locked());
  f.setState({phase:'idle',operation:''});await f.controller.tick();
  f.setState({phase:'saving',operation:'two'});await f.controller.tick();assert.equal(f.calls.at(-1).input.operation,'two');
 } finally {f.controller.dispose();}
});
test('a stale scope never acknowledges after its persistence promise resolves',async()=>{
 const f=fixture(),saving=deferred();f.registry.register(()=>saving.promise);await f.controller.tick();
 f.setState({phase:'saving',operation:'old'});const flight=f.controller.tick();await Promise.resolve();
 f.controller.dispose();saving.resolve();await flight;
 assert(!f.calls.some(c=>c.input.saved!==undefined));assert(!f.locked());
});
test('initial saving does not acknowledge an unloaded registry',async()=>{
 const f=fixture();f.setState({phase:'saving',operation:'pending'});
 try {await f.controller.tick();assert.equal(f.calls.at(-1).input.saved,false);assert.match(f.calls.at(-1).input.error,/恢复/);}finally{f.controller.dispose();}
});
test('persistence failure preserves rejection and limits errors by Unicode codepoints',async()=>{
 const f=fixture();f.registry.register(async()=>{throw Error('😀'.repeat(350));});
 try{await f.controller.tick();f.setState({phase:'saving',operation:'one'});await f.controller.tick();
 assert.equal(f.calls.at(-1).input.saved,false);assert.equal(Array.from(f.calls.at(-1).input.error).length,300);assert(!f.locked());
 }finally{f.controller.dispose();}
});
test('an unresponsive save times out, unlocks the editor, and never acknowledges a late completion',async()=>{
 const f=fixture({saveTimeoutMs:10}),saving=deferred();let signal;
 f.registry.register(s=>{signal=s;return saving.promise;});
 try {
  await f.controller.tick();f.setState({phase:'saving',operation:'unresponsive'});
  await f.controller.tick();
  assert(signal.aborted);assert(!f.locked());
  assert.equal(f.calls.at(-1).input.saved,false);
  assert.match(f.calls.at(-1).input.error,/保存响应超时/);
  saving.resolve();await Promise.resolve();await Promise.resolve();
  assert(!f.calls.some(c=>c.input.saved===true));
 } finally {saving.resolve();f.controller.dispose();}
});
test('unsupported service is not sent speculative session requests',async()=>{
 const f=fixture();f.setSupported(false);try{await f.controller.tick();await f.controller.tick();assert.equal(f.calls.length,0);assert(f.changes.at(-1).connected);}finally{f.controller.dispose();}
});
test('close rollback uses a new lease and verifies registration before unlocking',async()=>{
 const f=fixture();try{await f.controller.tick();const old=f.calls[0].input.id;
 const resume=await f.controller.close();assert(f.locked());assert(f.calls.at(-1).input.close);
 await resume();assert.notEqual(f.calls.at(-1).input.id,old);assert(!f.locked());
 }finally{f.controller.dispose();}
});
test('unknown close acknowledgement cannot reuse a possibly sealed lease',async()=>{
 const f=fixture();try{await f.controller.tick();const old=f.calls[0].input.id;f.setFailClose(true);
 await assert.rejects(f.controller.close(),/unknown close/);assert.notEqual(f.calls.at(-1).input.id,old);assert(!f.locked());
 }finally{f.controller.dispose();}
});
test('pagehide cancels pending heartbeat before keepalive close; BFCache returns with a new lease',async()=>{
 const f=fixture();try{await f.controller.tick();const old=f.calls[0].input.id;
 f.controller.pageHide();assert(f.calls[0].options.signal.aborted);assert(f.calls.at(-1).input.close);assert(f.calls.at(-1).options.keepalive);
 await f.controller.pageShow();assert.notEqual(f.calls.at(-1).input.id,old);
 }finally{f.controller.dispose();}
});
test('registry includes new participants and skips those removed while another save runs',async()=>{
 const registry=new EditorSaveRegistry(),pending=deferred(),calls=[];
 registry.register(async()=>{calls.push('first');await pending.promise;});const remove=registry.register(async()=>calls.push('removed'));
 const flush=registry.flush(new AbortController().signal);remove();registry.register(async()=>calls.push('new'));pending.resolve();await flush;
 assert.deepEqual(calls,['first','new']);
});
test('old identity cleanup cannot clear the new account binding; retired IDs rotate',()=>{
 const first=bindEditorSessionIdentity('test','old'),second=bindEditorSessionIdentity('test','new');first();assert.equal(getEditorSessionId('test'),'new');second();assert.equal(getEditorSessionId('test'),undefined);
 const id=editorSessionIdentity('account','service');assert.equal(editorSessionIdentity('account','service'),id);
 retireEditorSessionIdentity('account','service',id);assert.notEqual(editorSessionIdentity('account','service'),id);
 assert.notEqual(editorSessionIdentity('other','service'),id);
});
test('public browser port validates application and forwards cancellation/keepalive',async()=>{
 const calls=[],request=async(path,init)=>{calls.push({path,init});return new Response(JSON.stringify(path==='/ready'?{application:'app',instance:'instance',capabilities:['editor-save-barrier']}:{phase:'idle',operation:''}));};
 const port=createEditorSessionPort({application:'app',request});const signal=new AbortController().signal;
 assert.equal((await port.inspect(signal)).supported,true);await port.poll({id:'id',close:true},{signal,keepalive:true});assert.equal(calls[1].init.signal,signal);assert(calls[1].init.keepalive);
 await assert.rejects(createEditorSessionPort({application:'other',request}).inspect(signal),/其他应用/);
});
test('non-editing pages retire their lease, stay mounted, and activate a fresh lease for writes',async()=>{
 const f=fixture({releaseIdleLeases:true});
 try {
  await f.controller.tick();const first=f.calls[0].input.id;
  await f.controller.tick();assert(f.calls.at(-1).input.close);
  const count=f.calls.length;for(let i=0;i<100;i++)await f.controller.tick();assert.equal(f.calls.length,count);
  const release=await f.controller.beginRequest();assert.notEqual(f.calls.at(-1).input.id,first);
  await f.controller.tick();assert(!f.calls.at(-1).input.close);
  release();release();await f.controller.tick();assert(f.calls.at(-1).input.close);
  assert(f.changes.at(-1).connected);
 }finally{f.controller.dispose();}
});
test('concurrent writes keep a temporary lease until both complete',async()=>{
 const f=fixture({releaseIdleLeases:true});try{
  await f.controller.tick();await f.controller.tick();
  const [one,two]=await Promise.all([f.controller.beginRequest(),f.controller.beginRequest()]);
  one();await f.controller.tick();assert(!f.calls.at(-1).input.close);
  two();await f.controller.tick();assert(f.calls.at(-1).input.close);
 }finally{f.controller.dispose();}
});
test('save callback writes do not wait on their own controller flight',async()=>{
 const f=fixture({releaseIdleLeases:true,saveTimeoutMs:200});
 f.registry.register(async()=>{const release=await f.controller.beginRequest();release();});
 try{await f.controller.tick();f.setState({phase:'saving',operation:'save-write'});await f.controller.tick();assert.equal(f.calls.at(-1).input.saved,true);}finally{f.controller.dispose();}
});
test('uncertain idle close is retried without reusing its old lease for a write',async()=>{
 const f=fixture({releaseIdleLeases:true});try{
  await f.controller.tick();const first=f.calls[0].input.id;f.setFailClose(true);await f.controller.tick();assert.match(f.changes.at(-1).error,/unknown close/);
  f.setFailClose(false);const release=await f.controller.beginRequest();
  assert.notEqual(f.calls.at(-1).input.id,first);
  assert(f.calls.slice(1).filter(c=>c.input.id===first).every(c=>c.input.close||c===f.calls[1]));
  release();
 }finally{f.controller.dispose();}
});
test('a dirty interaction and real save participants never retire as an empty page',async()=>{
 const f=fixture({releaseIdleLeases:true});try{
  f.setClean(false);await f.controller.tick();await f.controller.tick();assert(!f.calls.some(c=>c.input.close));
  f.setClean(true);const remove=f.registry.register(async()=>{});await f.controller.tick();assert(!f.calls.some(c=>c.input.close));
  remove();await f.controller.tick();assert(f.calls.at(-1).input.close);
 }finally{f.controller.dispose();}
});
test('BFCache return from an idle page re-registers once before becoming dormant again',async()=>{
 const f=fixture({releaseIdleLeases:true});try{await f.controller.tick();await f.controller.tick();const old=f.calls[0].input.id;f.controller.pageHide();await f.controller.pageShow();assert.notEqual(f.calls.at(-1).input.id,old);assert(!f.calls.at(-1).input.close);await f.controller.tick();assert(f.calls.at(-1).input.close);}finally{f.controller.dispose();}
});
test('signout cannot hide an unconfirmed idle close',async()=>{
 const f=fixture({releaseIdleLeases:true});try{
  await f.controller.tick();f.setFailClose(true);await f.controller.tick();
  await assert.rejects(f.controller.close(),/unknown close/);
  f.setFailClose(false);await f.controller.close();assert(f.calls.at(-1).input.close);
 }finally{f.controller.dispose();}
});

test('native close flushes save callbacks while editor writes can still register',async()=>{
 const f=fixture({releaseIdleLeases:true,saveTimeoutMs:200});let saved=false;
 f.registry.register(async()=>{const release=await f.controller.beginRequest();saved=true;release();});
 try{await f.controller.tick();await f.controller.close();assert(saved);assert(f.calls.at(-1).input.close);await assert.rejects(f.controller.beginRequest(),/已关闭/);}finally{f.controller.dispose();}
});
test('a clean dormant page closes without contacting a stopped backend',async()=>{
 const f=fixture({releaseIdleLeases:true});
 try{await f.controller.tick();await f.controller.tick();const count=f.calls.length;f.port.poll=async()=>{throw Error('Failed to fetch')};await f.controller.close();assert.equal(f.calls.length,count);}finally{f.controller.dispose();}
});
