import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,mkdir,readFile,writeFile,rm,chmod} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawn} from 'node:child_process';
import {once,EventEmitter} from 'node:events';
import {pathToFileURL} from 'node:url';
import {claimDevelopmentRecord,readDevelopmentRecord,installDevelopmentShutdown} from '../packages/js/runtime/desktop/development-controller.mjs';

test('dead records are reclaimed, live owners are retained and a successor is never removed',async t=>{
 const directory=await mkdtemp(join(tmpdir(),'fpl-controller-')),record=join(directory,'controller.json');
 t.after(()=>rm(directory,{recursive:true,force:true}));
 const child=spawn(process.execPath,['-e','process.exit(0)']);await once(child,'exit');
 await writeFile(record,JSON.stringify({pid:child.pid}),{mode:0o600});
 const lease=await claimDevelopmentRecord(record,{id:'first'});
 assert.equal((await readDevelopmentRecord(record)).pid,process.pid);
 await assert.rejects(claimDevelopmentRecord(record,{id:'second'}),/已有热开发控制记录/);
 await writeFile(record,JSON.stringify({pid:process.pid,id:'successor'}));await lease.release();
 assert.equal(JSON.parse(await readFile(record,'utf8')).id,'successor');
 await chmod(record,0o644);await assert.rejects(readDevelopmentRecord(record),/权限不安全/);
});
test('signals share one save attempt and a refusal permits an explicit retry',async()=>{
 const target=new EventEmitter();let close=0,done=0,reject=0,refuse=true;
 const dispose=installDevelopmentShutdown(async()=>{close++;if(refuse)throw Error('draft')},{target,stopped:()=>done++,failed:()=>reject++});
 try{
  target.emit('SIGHUP');target.emit('SIGTERM');await new Promise(setImmediate);
  assert.deepEqual([close,done,reject],[1,0,1]);
  refuse=false;target.emit('SIGINT');await new Promise(setImmediate);assert.deepEqual([close,done,reject],[2,1,1]);
 }finally{dispose()}
 assert.equal(target.listenerCount('SIGHUP'),0);
});
test('second Ctrl+C explicitly forces once, including while normal stop is blocked',async()=>{
 const target=new EventEmitter();let rejectNormal,normal=0,forced=0,done=0,failed=0;const warnings=[];
 const pending=new Promise((_resolve,reject)=>{rejectNormal=reject});
 const dispose=installDevelopmentShutdown(()=>{normal++;return pending},{target,force:async()=>{forced++},stopped:()=>done++,failed:()=>failed++,warn:value=>warnings.push(value)});
 try{
  target.emit('SIGINT');await new Promise(setImmediate);assert.equal(normal,1);assert.equal(forced,0);
  target.emit('SIGINT');target.emit('SIGINT');await new Promise(setImmediate);assert.equal(forced,1);assert.equal(done,1);
  rejectNormal(Error('late task barrier'));await new Promise(setImmediate);assert.equal(failed,0);assert.equal(done,1);assert.equal(warnings.length,2);
 }finally{dispose()}
});
test('terminal hangup closes a real development listener and releases its record',async t=>{
 const directory=await mkdtemp(join(tmpdir(),'fpl-controller-hup-')),record=join(directory,'controller.json');
 t.after(()=>rm(directory,{recursive:true,force:true}));
 const module=pathToFileURL(new URL('../packages/js/runtime/desktop/development-controller.mjs',import.meta.url).pathname).href;
 const script=`import {createServer} from 'node:http';import {claimDevelopmentRecord,installDevelopmentShutdown} from ${JSON.stringify(module)};
 const server=createServer((q,r)=>r.end('ready'));await new Promise(r=>server.listen(0,'127.0.0.1',r));
 const lease=await claimDevelopmentRecord(${JSON.stringify(record)},{port:server.address().port});
 installDevelopmentShutdown(async()=>{await new Promise(r=>server.close(r));await lease.release()},{stopped:()=>process.exit(0)});
 process.send(server.address().port);`;
 const child=spawn(process.execPath,['--input-type=module','-e',script],{stdio:['ignore','ignore','inherit','ipc']});
 t.after(()=>{if(child.exitCode===null&&child.signalCode===null)child.kill('SIGKILL')});
 const [port]=await once(child,'message'),exited=once(child,'exit');
 child.kill('SIGHUP');assert.equal((await exited)[0],0);
 await assert.rejects(readFile(record),{code:'ENOENT'});
 await assert.rejects(fetch('http://127.0.0.1:'+port));
});
test('repeated terminal interrupts do not abort force shutdown status probes', {timeout:5000},async t=>{
 const directory=await mkdtemp(join(tmpdir(),'fpl-force-signals-'));await mkdir(join(directory,'scripts'));
 t.after(()=>rm(directory,{recursive:true,force:true}));
 await writeFile(join(directory,'scripts/local-source.mjs'),`process.on('SIGINT',()=>process.exit(99));setTimeout(()=>console.log(JSON.stringify({application:{running:false}})),200);`);
 const controller=new URL('../packages/js/runtime/desktop/development-controller.mjs',import.meta.url).href;
 const native=new URL('../packages/js/runtime/desktop/native-source.mjs',import.meta.url).href;
 const child=spawn(process.execPath,['--input-type=module','-e',`import {installDevelopmentShutdown} from ${JSON.stringify(controller)};import {controlSourceService} from ${JSON.stringify(native)};
 setInterval(()=>{},1000);installDevelopmentShutdown(async()=>{throw Error('blocked')},{force:async()=>{const status=controlSourceService(${JSON.stringify(directory)},'status',{isolated:true});process.send('forcing');await status},warn:()=>{},failed:error=>{if(error.message!=='blocked'){process.send(error.message);process.exit(1)}},stopped:()=>process.send('done',()=>process.exit(0))});process.send('ready');`],{detached:true,stdio:['ignore','ignore','inherit','ipc']});
 t.after(()=>{if(child.exitCode===null&&child.signalCode===null)try{process.kill(-child.pid,'SIGKILL')}catch{}});
 await once(child,'message');const exited=once(child,'exit');
 const forcing=new Promise(resolve=>child.on('message',message=>{if(message==='forcing')resolve()}));
 process.kill(-child.pid,'SIGINT');await new Promise(r=>setTimeout(r,30));process.kill(-child.pid,'SIGINT');
 await forcing;process.kill(-child.pid,'SIGINT');
 assert.equal((await exited)[0],0);
});
