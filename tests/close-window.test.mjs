import test from 'node:test';
import assert from 'node:assert/strict';
import {closeWindow, stopService} from '../packages/js/runtime/desktop/close-window.mjs';
import {closeEditorSession, registerEditorSessionClose} from '../packages/js/design/editor-session/src/closeSession.ts';

for (const stage of ['save', 'stop']) {
  test(`${stage} failure asks once and only an unsaved draft authorizes discard`, async () => {
    const calls=[];let stops=0;
    await closeWindow({
      save: async()=>{calls.push('save');if(stage==='save')throw Error('draft A')},
      stop: async discard=>{calls.push(discard?'discard':'stop');if(stage==='stop'&&++stops===1)throw Error('task barrier')},
      resume: async()=>assert.fail('unexpected resume'),
      confirm: async(_error,context)=>{assert.equal(context.stage,stage);calls.push('confirm');return true},
      finish: ()=>calls.push('closed'),
    });
    assert.deepEqual(calls,stage==='save'?['save','confirm','discard','closed']:['save','stop','confirm','stop','closed']);
  });
}
test('return to editor preserves the service and resumes the session',async()=>{
  let resumed=false,closed=false;
  assert.equal(await closeWindow({save:async()=>{throw Error('draft')},stop:async()=>assert.fail('stopped'),resume:async()=>{resumed=true},confirm:async()=>false,finish:()=>{closed=true}}),false);
  assert.equal(resumed,true);assert.equal(closed,false);
});
test('discard only forwards editor consent and never overrides a provider task barrier',async()=>{
  const calls=[];
  const service=async(...args)=>{calls.push(args);throw Error('application_stop_blocked')};
  await assert.rejects(stopService(service,false),/application_stop_blocked/);
  await assert.rejects(stopService(service,true),/application_stop_blocked/);
  assert.deepEqual(calls,[['stop'],['stop','--discard']]);
});
test('unconfirmed or malformed stop results never count as stopped',async()=>{
 for(const result of [undefined,{}, {running:true,pid:1234}, {running:0}])
  await assert.rejects(stopService(async()=>result,false),/停止结果未确认/);
 await stopService(async()=>({running:false}),false);
});
test('a failed confirmed retry restores the editor once and preserves the stop error',async()=>{
 let restores=0;const args=[];
 await assert.rejects(closeWindow({save:async()=>{},stop:async discard=>{args.push(discard);throw Error('task barrier')},
  confirm:async()=>true,resume:async()=>{restores++;throw Error('resume failed')},finish:()=>assert.fail('closed despite task barrier')}),/task barrier/);
 assert.equal(restores,1);assert.deepEqual(args,[false,false]);
});
test('a refused discard restores the saved participants and leaves the window open',async()=>{
 let restored=false;
 await assert.rejects(closeWindow({save:async()=>{throw Error('draft')},stop:async discard=>{assert(discard);throw Error('task barrier')},
  confirm:async()=>true,resume:async()=>{restored=true},finish:()=>assert.fail('closed')}),/task barrier/);
 assert(restored);
});
test('a failed return-to-editor recovery is attempted only once',async()=>{
 let restores=0;
 await assert.rejects(closeWindow({save:async()=>{throw Error('draft')},confirm:async()=>false,
  resume:async()=>{restores++;throw Error('resume failed')},finish:()=>assert.fail('closed')}),/resume failed/);
 assert.equal(restores,1);
});
test('a failed resume never prevents the remaining editors from recovering or masks the save error',async()=>{
  globalThis.window=new EventTarget();let resumed=false;
  const off=[registerEditorSessionClose('scope',async()=>async()=>{throw Error('resume A')}),registerEditorSessionClose('scope',async()=>async()=>{resumed=true}),registerEditorSessionClose('scope',async()=>{throw Error('draft C')})];
  try{await assert.rejects(closeEditorSession('scope'),/draft C/);assert.equal(resumed,true)}finally{off.forEach(fn=>fn())}
});

test('confirmed stop releases the target process and its listening port', async t => {
  const {spawn} = await import('node:child_process');
  const {connect} = await import('node:net');
  const {once} = await import('node:events');
  const child=spawn(process.execPath,['-e',`const s=require('node:http').createServer((q,r)=>r.end('ready'));s.listen(0,'127.0.0.1',()=>process.send(s.address().port));`],{stdio:['ignore','ignore','ignore','ipc']});
  t.after(()=>{if(child.exitCode===null&&child.signalCode===null)child.kill('SIGKILL')});
  const [port]=await once(child,'message');
  const exited=once(child,'exit');
  await assert.rejects(stopService(async()=>{throw Error('task barrier')},true),/task barrier/);
  assert.equal(child.exitCode,null);assert.equal(child.signalCode,null);
  await new Promise((resolve,reject)=>{const socket=connect(port,'127.0.0.1');socket.once('error',reject);socket.once('connect',()=>{socket.destroy();resolve()})});
  await stopService(async action=>{
    assert.equal(action,'stop');child.kill('SIGTERM');await exited;return {running:false};
  },false);
  await exited;
  await new Promise((resolve,reject)=>{
    const socket=connect(port,'127.0.0.1');
    socket.once('error',error=>error.code==='ECONNREFUSED'?resolve():reject(error));
    socket.once('connect',()=>{socket.destroy();reject(Error('port remains open'))});
  });
});
test('managed window discard releases its own editor even when it does not own backend',async()=>{
 const calls=[];
 assert.equal(await closeWindow({
  save:async()=>{throw Error('local unsaved');},
  confirm:async()=>true,
  discard:async()=>{calls.push('discard-this-window');},
  resume:async()=>{calls.push('resume');},
  finish:async()=>{calls.push('close');},
 }),true);
 assert.deepEqual(calls,['discard-this-window','close']);
});
