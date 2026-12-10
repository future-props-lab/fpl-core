import test from 'node:test';
import assert from 'node:assert/strict';
import {closeWindow, stopService} from '../packages/js/runtime/desktop/close-window.mjs';
import {closeEditorSession, registerEditorSessionClose} from '../packages/js/design/editor-session/src/closeSession.ts';

for (const stage of ['save', 'stop']) {
  test(`${stage} failure asks once, explicit discard bypasses another save attempt`, async () => {
    const calls=[];
    await closeWindow({
      save: async()=>{calls.push('save');if(stage==='save')throw Error('draft A')},
      stop: async discard=>{calls.push(discard?'discard':'stop');if(!discard)throw Error('draft B')},
      resume: async()=>assert.fail('unexpected resume'),
      confirm: async()=>{calls.push('confirm');return true},
      finish: ()=>calls.push('closed'),
    });
    assert.deepEqual(calls,stage==='save'?['save','confirm','discard','closed']:['save','stop','confirm','discard','closed']);
  });
}
test('return to editor preserves the service and resumes the session',async()=>{
  let resumed=false,closed=false;
  assert.equal(await closeWindow({save:async()=>{throw Error('draft')},stop:async()=>assert.fail('stopped'),resume:async()=>{resumed=true},confirm:async()=>false,finish:()=>{closed=true}}),false);
  assert.equal(resumed,true);assert.equal(closed,false);
});
test('shutdown barrier can terminate only after explicit discard',async()=>{
  const calls=[];
  const service=async action=>{if(action==='stop')throw Error('editor_save_failed');return {running:true,pid:1234}};
  await assert.rejects(stopService(service,false,{kill:()=>assert.fail('kill before discard')}),/editor_save_failed/);
  await stopService(service,true,{kill:(_pid,signal)=>{calls.push(signal);if(signal===0)throw Object.assign(Error(),{code:'ESRCH'})}});
  assert.deepEqual(calls,['SIGTERM',0]);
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
  await stopService(async action=>{
    if(action==='stop')throw Error('editor_save_failed');
    return {running:true,pid:child.pid};
  },true);
  await exited;
  await new Promise((resolve,reject)=>{
    const socket=connect(port,'127.0.0.1');
    socket.once('error',error=>error.code==='ECONNREFUSED'?resolve():reject(error));
    socket.once('connect',()=>{socket.destroy();reject(Error('port remains open'))});
  });
});
