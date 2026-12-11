import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,chmod,readFile,rm,realpath} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {createHash} from 'node:crypto';
import {forceStopService,recordForcedStop,forceCloseRecordedController} from '../packages/js/runtime/desktop/forced-stop.mjs';
const state=()=>({schema_version:1,runtime:'go',service:'dsh-fixture',instance:'fixture',data_root_sha256:'a'.repeat(64),boot_id:'b'.repeat(32),pid:12345,origin:'http://127.0.0.1:19300',running:true,ready:false});

test('force is explicit, records consent first and escalates only the same authenticated instance',async()=>{
 let running=true;const calls=[];
 const result=await forceStopService(async action=>{assert.equal(action,'status');return {...state(),running}},
  {record:async()=>{calls.push('record')},identity:async()=> 'original-process',graceMs:0,killMs:0,kill:(_pid,signal)=>{calls.push(signal);if(signal==='SIGKILL')running=false}});
 assert.equal(result.running,false);assert.deepEqual(calls,['record','SIGTERM','SIGKILL']);
});
test('replacement instances and missing audit never authorize a signal',async()=>{
 let changed=false,cancelled=false;
 await assert.rejects(forceStopService(async()=>({...state(),boot_id:(changed?'c':'b').repeat(32)}),{
  record:async()=>{changed=true;return {cancel:()=>{cancelled=true}}},kill:()=>assert.fail('replacement killed')}),/实例已改变/);
 assert(cancelled);
 await assert.rejects(forceStopService(async()=>state(),{kill:()=>assert.fail('unaudited kill')}),/记录用户意图/);
});
test('an unresponsive status after TERM is uncertainty, not permission to kill a different process',async()=>{
 let signalled=false;const signals=[];
 await assert.rejects(forceStopService(async()=>{if(signalled)throw Error('unknown status');return state()},
  {record:async()=>{},identity:async()=>signalled?'replacement-process':'original-process',graceMs:0,kill:(_pid,signal)=>{signals.push(signal);signalled=true}}),/unknown status/);
 assert.deepEqual(signals,['SIGTERM']);
});
test('a verified process whose control endpoint closes but cleanup hangs can still be force killed',async t=>{
 const child=spawn(process.execPath,['-e',`const s=require('node:http').createServer((q,r)=>r.end('ready'));process.on('SIGTERM',()=>{s.close();process.send('endpoint-closed')});setInterval(()=>{},1000);s.listen(0,'127.0.0.1',()=>process.send(s.address().port));`],{stdio:['ignore','ignore','inherit','ipc']});
 t.after(()=>{if(child.exitCode===null&&child.signalCode===null)child.kill('SIGKILL')});
 const [port]=await once(child,'message');let closed=false;
 child.on('message',message=>{if(message==='endpoint-closed')closed=true});
 const original={...state(),pid:child.pid,origin:'http://127.0.0.1:'+port};
 await forceStopService(async()=>{
  if(child.signalCode!==null||child.exitCode!==null)return {...original,running:false};
  if(closed)throw Error('control endpoint closed');return original;
 },{record:async()=>{},graceMs:100,killMs:1000});
 assert.equal(child.signalCode,'SIGKILL');
});
test('force closes a real blocked service, releases its port and retains a private recovery intent',async t=>{
 const root=await realpath(await mkdtemp(join(tmpdir(),'fpl-force-')));await chmod(root,0o700);t.after(()=>rm(root,{recursive:true,force:true}));
 const child=spawn(process.execPath,['-e',`const s=require('node:http').createServer((q,r)=>r.end('ready'));s.listen(0,'127.0.0.1',()=>process.send(s.address().port));`],{stdio:['ignore','ignore','inherit','ipc']});
 t.after(()=>{if(child.exitCode===null&&child.signalCode===null)child.kill('SIGKILL')});
 const [port]=await once(child,'message');
 const original={...state(),pid:child.pid,origin:'http://127.0.0.1:'+port,data_root_sha256:createHash('sha256').update(root).digest('hex')};
 await forceStopService(async action=>{assert.equal(action,'status');return {...original,running:child.exitCode===null&&child.signalCode===null}},
  {record:value=>recordForcedStop(root,value)});
 const proof=JSON.parse(await readFile(join(root,'go-force-stop.json'),'utf8'));
 assert.equal(proof.previous.boot_id,original.boot_id);assert.equal(proof.state,'pending');
 await assert.rejects(readFile(join(root,'.go-force-stop-command.json')),{code:'ENOENT'});
 await assert.rejects(fetch(original.origin));
});
test('an older controller can be force closed only after its private lease and endpoint are verified',async t=>{
 const root=await mkdtemp(join(tmpdir(),'fpl-force-controller-')),path=join(root,'controller.json');t.after(()=>rm(root,{recursive:true,force:true}));
 const module=new URL('../packages/js/runtime/desktop/development-controller.mjs',import.meta.url).href;
 const child=spawn(process.execPath,['--input-type=module','-e',`import {createServer} from 'node:http';import {claimDevelopmentRecord} from ${JSON.stringify(module)};
 const s=createServer((q,r)=>r.end('verified'));await new Promise(r=>s.listen(0,'127.0.0.1',r));await claimDevelopmentRecord(${JSON.stringify(path)},{port:s.address().port});process.send(s.address().port);`],{stdio:['ignore','ignore','inherit','ipc']});
 t.after(()=>{if(child.exitCode===null&&child.signalCode===null)child.kill('SIGKILL')});
 const [port]=await once(child,'message');
 await assert.rejects(forceCloseRecordedController(path,{verify:async()=>false}),/归属未确认/);assert.equal(child.exitCode,null);
 await forceCloseRecordedController(path,{verify:async record=>record.port===port&&(await fetch('http://127.0.0.1:'+port)).ok});
 await assert.rejects(readFile(path),{code:'ENOENT'});await assert.rejects(fetch('http://127.0.0.1:'+port));
});
