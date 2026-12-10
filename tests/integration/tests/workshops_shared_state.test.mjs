import {test} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp, mkdir, writeFile, readFile, rm, stat} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {desktopStateRoot, existingDesktopState} from '../repos/fpl-core/packages/js/runtime/desktop/state.mjs';
import {claimDesktopState} from '../repos/fpl-core/packages/js/runtime/desktop/lifecycle.mjs';

test('both launchers resolve the existing embedded product and never create a missing store',async()=>{
 const base=await mkdtemp(join(tmpdir(),'fpl-state-'));
 try {
  const options={appData:base,env:{}}, id='dsh-video-editor';
  const root=desktopStateRoot(id,options);
  assert.equal(root,join(base,'FPL',id));
  await assert.rejects(existingDesktopState(id,options),/未创建空库/);
  await assert.rejects(stat(root),{code:'ENOENT'});
  await mkdir(join(root,'core/identity'),{recursive:true});
  await writeFile(join(root,'go-owner.json'),JSON.stringify({schema_version:1,runtime:'go',embedded_core:true,application_id:id}));
  await writeFile(join(root,'core/identity/identity.db'),'fixture');
  await writeFile(join(root,'identity.json'),JSON.stringify({mode:'embedded',id}));
  assert.equal(await existingDesktopState(id,options),await import('node:fs/promises').then(fs=>fs.realpath(root)));
  await writeFile(join(root,'identity.json'),JSON.stringify({mode:'embedded',id:'dsh-other'}));
  await assert.rejects(existingDesktopState(id,options),/身份不匹配/);
 } finally {await rm(base,{recursive:true,force:true});}
});

test('handoff authenticates callers, preserves dirty state, waits for tasks, then releases',async()=>{
 const root=await mkdtemp(join(tmpdir(),'fpl-handoff-'));let first,second;
 try {
  let state='dirty',calls=0;
  first=await claimDesktopState(root,{mode:'desktop',onSwitch:async()=>{calls++;if(state==='stopping')setTimeout(()=>void first.release(),20);return {state};}});
  first.ready();
  const record=JSON.parse(await readFile(join(root,'.desktop-runtime.json'),'utf8'));
  assert.equal((await stat(join(root,'.desktop-runtime.json'))).mode&0o077,0);
  const url=`http://127.0.0.1:${record.port}/switch`;
  assert.equal((await fetch(url,{method:'POST'})).status,403);
  assert.equal((await fetch(url,{method:'POST',headers:{'x-fpl-runtime':record.token,Origin:'https://foreign.invalid'}})).status,403);
  assert.equal(calls,0);
  await assert.rejects(claimDesktopState(root,{mode:'hot-dev',onSwitch:async()=>({state:'busy'})}),/未保存/);
  state='busy';
  second=await claimDesktopState(root,{mode:'hot-dev',onWait:status=>{assert(['busy','stopping'].includes(status));state='stopping';},onSwitch:async()=>({state:'busy'})});
  assert.equal(JSON.parse(await readFile(join(root,'.desktop-runtime.json'),'utf8')).mode,'hot-dev');
 } finally {await first?.release();await second?.release();await rm(root,{recursive:true,force:true});}
});
