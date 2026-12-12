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
 const f=fixture({pendingCloses:()=>['saved-old-window']});f.setSupported(false);try{await f.controller.tick();await f.controller.tick();assert.equal(f.calls.length,0);assert(f.changes.at(-1).connected);}finally{f.controller.dispose();}
});
test('native close waits for all application writes before publishing a saved close',async()=>{
 const f=fixture();let release;
 try{
  await f.controller.tick();release=await f.controller.beginRequest();let closed=false;
  const close=f.controller.close().then(()=>{closed=true});
  await new Promise(resolve=>setTimeout(resolve,20));assert(!closed);assert(!f.calls.some(c=>c.input.close));
  release();await close;assert(closed);assert.equal(f.calls.at(-1).input.saved,true);
 }finally{release?.();f.controller.dispose()}
});
test('an outstanding write times out without claiming a saved close',async()=>{
 const f=fixture({saveTimeoutMs:10});let release;
 try{
  await f.controller.tick();release=await f.controller.beginRequest();
  await assert.rejects(f.controller.close(),/保存响应超时/);assert(!f.calls.some(c=>c.input.saved===true));assert(!f.locked());
 }finally{release?.();f.controller.dispose()}
});
test('close also waits for a write started while the UI is settling',async()=>{
 let f,release,settles=0;
 const interaction={prepare:()=>()=>{},settled:async()=>{if(++settles===2)release=await f.controller.beginRequest()},verify(){},clean:()=>true,dispose(){}};
 f=fixture({interaction});
 try{
  await f.controller.tick();let closed=false;const closing=f.controller.close().then(()=>{closed=true});
  await new Promise(resolve=>setTimeout(resolve,20));assert(release);assert(!closed);
  release();await closing;assert(closed);
 }finally{release?.();f.controller.dispose()}
});
test('a new write invalidates the previous idle save proof before pagehide',async()=>{
 const f=fixture({releaseIdleLeases:true});f.registry.register(async()=>{});let release;
 try{
  await f.controller.tick();await f.controller.tick();release=await f.controller.beginRequest();release();
  const count=f.calls.length;f.controller.pageHide();assert(!f.calls.slice(count).some(c=>c.input.saved===true));
 }finally{release?.();f.controller.dispose()}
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
test('a close failure while paused can reconnect after the service resumes',async()=>{
 const f=fixture();
 try{
  await f.controller.tick();const poll=f.port.poll;let paused=true;
  f.port.poll=async(input,options)=>{
   if(input.close||paused)throw Error('application paused');
   return poll(input,options);
  };
  await assert.rejects(f.controller.close(),/application paused/);
  paused=false;await f.controller.tick();assert.equal(f.changes.at(-1).error,'');assert(!f.locked());
 }finally{f.controller.dispose()}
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
test('dirty interactions and failed persistence retain the lease; saved callbacks can retire',async()=>{
 const f=fixture({releaseIdleLeases:true});try{
  f.setClean(false);await f.controller.tick();await f.controller.tick();assert(!f.calls.some(c=>c.input.close));
  f.setClean(true);const remove=f.registry.register(async()=>{throw Error('recovery pending')});await f.controller.tick();assert(!f.calls.some(c=>c.input.close));
  remove();let saves=0;f.registry.register(async()=>{saves++});
  await f.controller.tick();assert(f.calls.at(-1).input.close);assert.equal(f.calls.at(-1).input.saved,true);
  const count=f.calls.length;for(let i=0;i<20;i++)await f.controller.tick();assert.equal(f.calls.length,count);assert.equal(saves,1);
 }finally{f.controller.dispose();}
});
test('an idle verification waits for persistence and does not close across a concurrent write',async()=>{
 const f=fixture({releaseIdleLeases:true}),pending=deferred();
 f.registry.register(()=>pending.promise);
 try{
  await f.controller.tick();const flight=f.controller.tick();await Promise.resolve();
  assert(!f.calls.some(c=>c.input.close));
  const release=await f.controller.beginRequest();pending.resolve();await flight;
  assert(!f.calls.some(c=>c.input.close));release();await f.controller.tick();assert(f.calls.at(-1).input.close);
 }finally{pending.resolve();f.controller.dispose()}
});
test('registering loading or recovery UI wakes a dormant editor without claiming a save',async()=>{
 const f=fixture({releaseIdleLeases:true});
 try{
  await f.controller.tick();await f.controller.tick();
  f.registry.register(async()=>{throw Error('loading')});
  await f.controller.tick();assert(!f.calls.at(-1).input.close);
  await f.controller.tick();assert(!f.calls.at(-1).input.close);
  await assert.rejects(f.controller.close(),/loading/);
 }finally{f.controller.dispose()}
});
test('a verified clean close carries its receipt even if the stop begins after the last poll',async()=>{
 const f=fixture();
 try{await f.controller.tick();await f.controller.close();
  assert.equal(f.calls.at(-1).input.close,true);assert.equal(f.calls.at(-1).input.saved,true);
 }finally{f.controller.dispose()}
});
test('a new controller replays only saved retirement proofs before registering its own window',async()=>{
 const confirmed=[],pending=['saved-old-window'];
 const f=fixture({pendingCloses:()=>pending,confirmClose:(_service,id)=>{confirmed.push(id);pending.splice(pending.indexOf(id),1)}});
 try{await f.controller.tick();assert.deepEqual(f.calls[0].input,{id:'saved-old-window',close:true,saved:true,idle:true});assert.deepEqual(confirmed,['saved-old-window']);assert(!f.calls[1].input.close)}finally{f.controller.dispose()}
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
test('a stable editing window remains registered between saves and uses one ID',async()=>{
 const f=fixture();
 try{
  await f.controller.tick();const first=f.calls.at(-1).input.id;
  for(let i=0;i<20;i++){const end=await f.controller.beginRequest();end();await f.controller.tick();}
  assert(f.calls.every(c=>c.input.id===first));
  assert(!f.calls.some(c=>c.input.close));
 }finally{f.controller.dispose();}
});
test('explicit discard retires only its controller without running failed persistence',async()=>{
 const first=fixture(),second=fixture();
 first.registry.register(async()=>{throw Error('local conflict')});
 try{
  await first.controller.tick();await second.controller.tick();
  await first.controller.close(true);
  assert(first.calls.some(c=>c.input.close));
  assert(!second.calls.some(c=>c.input.close));
 }finally{first.controller.dispose();second.controller.dispose();}
});
test('a settled frame cannot acknowledge before the saved render removes its unload guard',async()=>{
 const commit=deferred();let saves=0,commits=0;
 const f=fixture({committed:async()=>{commits++;await commit.promise;}});
 f.setClean(false);f.registry.register(async()=>{saves++;});
 try{
  await f.controller.tick();f.setState({phase:'saving',operation:'pending-render'});
  const flight=f.controller.tick();await new Promise(setImmediate);
  assert.equal(commits,1);assert(f.locked());assert(!f.calls.some(c=>c.input.saved!==undefined));
  f.setClean(true);commit.resolve();await flight;
  assert.equal(f.calls.at(-1).input.saved,true);assert.equal(saves,1);
 }finally{commit.resolve();f.controller.dispose();}
});
test('a committed render cannot bypass an unsaved draft or retry its save',async()=>{
 let saves=0,commits=0;
 const f=fixture({committed:async()=>{commits++;}});
 f.setClean(false);f.registry.register(async()=>{saves++;});
 try{
  await f.controller.tick();f.setState({phase:'saving',operation:'dirty'});await f.controller.tick();
  assert.equal(commits,1);assert.equal(saves,1);assert.equal(f.calls.at(-1).input.saved,false);
  assert.match(f.calls.at(-1).input.error,/unsaved/);assert(!f.locked());
 }finally{f.controller.dispose();}
});
test('an explicit revision conflict fails immediately without a render wait or second save',async()=>{
 let saves=0,commits=0;
 const f=fixture({committed:async()=>{commits++;}});
 f.registry.register(async()=>{saves++;throw Error('409 revision conflict');});
 try{
  await f.controller.tick();f.setState({phase:'saving',operation:'conflict'});await f.controller.tick();
  assert.equal(commits,0);assert.equal(saves,1);assert.equal(f.calls.at(-1).input.saved,false);
  assert.equal(f.calls.at(-1).input.error,'409 revision conflict');assert(!f.locked());
 }finally{f.controller.dispose();}
});
test('a stalled render shares the save deadline and cannot acknowledge after timeout',async()=>{
 let signal;const commit=deferred();
 const f=fixture({saveTimeoutMs:30,committed:s=>{signal=s;return commit.promise;}});
 f.registry.register(async()=>{});
 try{
  await f.controller.tick();f.setState({phase:'saving',operation:'stalled'});await f.controller.tick();
  assert.equal(f.calls.at(-1).input.saved,false);assert.match(f.calls.at(-1).input.error,/保存响应超时/);
  assert(signal.aborted);assert(!f.locked());
  commit.resolve();await new Promise(setImmediate);assert(!f.calls.some(c=>c.input.saved===true));
 }finally{commit.resolve();f.controller.dispose();}
});
test('a write started by the saved render is drained without resubmitting persistence',async()=>{
 let release,saves=0,commits=0;
 const f=fixture({committed:async()=>{if(++commits===1)release=await f.controller.beginRequest();}});
 f.registry.register(async()=>{saves++;});
 try{
  await f.controller.tick();const flight=f.controller.close();await new Promise(setImmediate);
  assert(release);assert(!f.calls.some(c=>c.input.close));release();await flight;
  assert.equal(commits,2);assert.equal(saves,1);assert(f.calls.at(-1).input.close);
 }finally{release?.();f.controller.dispose();}
});
test('retiring the scope cancels its outstanding render wait without acknowledging',async()=>{
 const commit=deferred();let signal;
 const f=fixture({committed:s=>{signal=s;return commit.promise;}});
 try{
  await f.controller.tick();f.setState({phase:'saving',operation:'old-scope'});
  const flight=f.controller.tick();await new Promise(setImmediate);assert(signal);
  f.controller.dispose();assert(signal.aborted);commit.resolve();await flight;
  assert(!f.calls.some(c=>c.input.saved!==undefined));assert(!f.locked());
 }finally{commit.resolve();f.controller.dispose();}
});
