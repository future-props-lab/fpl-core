import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,mkdir,writeFile,readFile,rm,cp,copyFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {spawn} from 'node:child_process';
import {promisify} from 'node:util';
import {execFile} from 'node:child_process';
import {once} from 'node:events';
import {setTimeout as delay} from 'node:timers/promises';
import {request as httpRequest} from 'node:http';

const mechanism=new URL('../packages/js/runtime/desktop/workshop-development.mjs',import.meta.url).href;
async function eventually(read){
 for(let i=0;i<200;i++){
  try{const value=await read();if(value)return value}catch(error){if(!['ENOENT'].includes(error.code)&&!(error instanceof SyntaxError))throw error}
  await delay(10);
 }
 throw Error('fixture did not become ready');
}
async function exited(child){
 if(child.exitCode!==null||child.signalCode!==null)return [child.exitCode,child.signalCode];
 const pending=once(child,'exit');
 const timeout=setTimeout(()=>child.kill('SIGKILL'),10000);
 try{return await pending}finally{clearTimeout(timeout)}
}
async function fixture(t,{holdClose=false,holdRelease=false}={}){
 const root=await mkdtemp(join(tmpdir(),'fpl-shared-controller-'));
 t.after(()=>rm(root,{recursive:true,force:true}));
 await mkdir(join(root,'control'));
 let selectedMechanism=mechanism;
 if(holdClose||holdRelease){
  let source=await readFile(new URL(mechanism),'utf8');
  if(holdClose)source=source.replace("from 'node:http'","from './held-http.mjs'");
  if(holdRelease)source=source.replace("from './development-controller.mjs'","from './held-lease.mjs'");
  source=source.replace(/from '\.\/([^']+)'/g,(match,name)=>['held-http.mjs','held-lease.mjs'].includes(name)?match:`from '${new URL(name,new URL('../packages/js/runtime/desktop/',import.meta.url)).href}'`);
  await writeFile(join(root,'held-controller.mjs'),source);
  await writeFile(join(root,'held-http.mjs'),`
   import {createServer as actualCreateServer} from 'node:http';
   import {writeFileSync} from 'node:fs';
   export function createServer(...args){const server=actualCreateServer(...args);
    server.close=()=>{writeFileSync('close-callback-held','yes');return server};return server;}
  `);
  await writeFile(join(root,'held-lease.mjs'),`
   import {claimDevelopmentRecord as actualClaim} from ${JSON.stringify(new URL('../packages/js/runtime/desktop/development-controller.mjs',import.meta.url).href)};
   export {readDevelopmentRecord,installDevelopmentShutdown} from ${JSON.stringify(new URL('../packages/js/runtime/desktop/development-controller.mjs',import.meta.url).href)};
   import {existsSync,writeFileSync} from 'node:fs';import {setTimeout as delay} from 'node:timers/promises';
   export async function claimDevelopmentRecord(...args){const lease=await actualClaim(...args);return {...lease,async release(){
    writeFileSync('release-entered','yes');while(existsSync('hold-release'))await delay(5);
    if(existsSync('fail-release'))throw Error('fixture release failed');return lease.release();}};}
  `);
  selectedMechanism=pathToFileURL(join(root,'held-controller.mjs')).href;
 }
 await writeFile(join(root,'entry.mjs'),`
  import {runWorkshopDevelopment} from ${JSON.stringify(selectedMechanism)};
  import {appendFileSync,existsSync} from 'node:fs';
  import {setTimeout as delay} from 'node:timers/promises';
  const products=[{id:'a',title:'A'},{id:'b',title:'B'}];
  const event=value=>appendFileSync('events',JSON.stringify(value)+'\\n');
  async function startProduct(product,options){
   event({type:'create',id:product.id,options});let closed=false;
   while(existsSync('delay-create'))await delay(5);
   if(existsSync('fail-create'))throw Error('fixture startup failed');
   return {id:product.id,url:'fixture:'+product.id,state:'synthetic',canClose:async()=>'idle',
    ensureStarted:async options=>event({type:'ensure',id:product.id,options}),
    close:async options=>{event({type:'close',id:product.id,options});
     if(options.force&&existsSync('force-fail'))throw Error('force refused');
     while(existsSync(options.force?'delay-force':'delay-close'))await delay(5);
     if(existsSync('refuse')&&!options.force&&!options.discard)throw Error('save not confirmed');closed=true;},
    get closed(){return closed},get backendRunning(){return !closed},get desktopRunning(){return !closed}};
  }
  await runWorkshopDevelopment({workspace:process.cwd(),products,startProduct});
 `);
 const children=[];
 t.after(async()=>{for(const child of children)if(child.exitCode===null&&child.signalCode===null){child.kill('SIGKILL');await exited(child)}});
 const launch=(args)=>{
  const child=spawn(process.execPath,['entry.mjs',...args],{cwd:root,env:{PATH:process.env.PATH,FPL_HOT_DEV_CONTROL_ROOT:join(root,'control')},stdio:['ignore','pipe','pipe']});
  let stdout='',stderr='';child.stdout.on('data',b=>stdout+=b);child.stderr.on('data',b=>stderr+=b);children.push(child);
  return {child,get stdout(){return stdout},get stderr(){return stderr}};
 };
 const record=()=>eventually(async()=>{const x=JSON.parse(await readFile(join(root,'control/controller.json'),'utf8'));return x.port&&x.token?x:null});
 const events=async()=>{try{return (await readFile(join(root,'events'),'utf8')).trim().split('\n').filter(Boolean).map(JSON.parse)}catch(error){if(error.code==='ENOENT')return [];throw error}};
 async function request(path,{method='GET',headers={},body,saved:provided}={}){
  const saved=provided||await record();return fetch('http://127.0.0.1:'+saved.port+path,{method,headers:{'x-dev-control':saved.token,...headers},body});
 }
 return {root,launch,record,events,request};
}

test('real controller authenticates status and additions, merging a second CLI launch',async t=>{
 const f=await fixture(t);const owner=f.launch(['a']);const saved=await f.record();
 await eventually(async()=>(await f.events()).some(e=>e.type==='create'));
 for(const headers of [{'x-dev-control':'wrong'},{Origin:'https://evil.invalid'},{'sec-fetch-site':'cross-site'}]){
  assert.equal((await f.request('/status',{headers})).status,403,JSON.stringify(headers));
 }
 const wrongHost=await new Promise((ok,fail)=>{const q=httpRequest({host:'127.0.0.1',port:saved.port,path:'/status',headers:{Host:'evil.invalid','x-dev-control':saved.token}},r=>{r.resume();ok(r.statusCode)});q.on('error',fail);q.end()});
 assert.equal(wrongHost,403);
 assert.deepEqual((await f.request('/status').then(r=>r.json())).map(x=>x.id),['a']);
 const invalid=await f.request('/start',{method:'POST',body:JSON.stringify({ids:['foreign']})});assert.equal(invalid.status,409);
 const added=f.launch(['b']);assert.equal((await exited(added.child))[0],0,added.stderr);
 const reused=f.launch(['a','--desktop']);assert.equal((await exited(reused.child))[0],0,reused.stderr);
 assert.equal((await f.record()).pid,saved.pid);
 assert.deepEqual((await f.events()).filter(x=>x.type==='create').map(x=>x.id),['a','b']);
 assert.equal((await f.events()).filter(x=>x.type==='ensure').length,1);
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);
 assert.equal((await exited(owner.child))[0],0,owner.stderr);
 await assert.rejects(readFile(join(f.root,'control/controller.json')),{code:'ENOENT'});
});

test('save refusal keeps the same controller and backend until an explicit successful retry',async t=>{
 const f=await fixture(t);const owner=f.launch(['a']);await f.record();
 await eventually(async()=>(await f.events()).length);
 await writeFile(join(f.root,'refuse'),'unsaved');
 const refused=await f.request('/stop',{method:'POST'});assert.equal(refused.status,409);assert.match(await refused.text(),/save not confirmed/);
 const status=await f.request('/status').then(r=>r.json());assert.equal(status[0].backendRunning,true);assert.equal(status[0].desktopRunning,true);
 await rm(join(f.root,'refuse'));
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);
 assert.equal((await exited(owner.child))[0],0);
 assert.equal((await f.events()).filter(x=>x.type==='create').length,1);
});

test('explicit force preserves unknown task records while discarding only its local synthetic runtime',async t=>{
 const f=await fixture(t);const owner=f.launch(['a']);await f.record();await eventually(async()=>(await f.events()).length);
 await writeFile(join(f.root,'refuse'),'unsaved');await writeFile(join(f.root,'task.json'),'unknown-original-request');
 assert.equal((await f.request('/stop?force=1',{method:'POST'})).status,200);
 assert.equal((await exited(owner.child))[0],0,owner.stderr);
 assert.equal(await readFile(join(f.root,'task.json'),'utf8'),'unknown-original-request');
 assert.equal((await f.events()).find(x=>x.type==='close').options.force,true);
});

test('the first signal keeps refused work, and a second signal explicitly escalates one close',async t=>{
 const f=await fixture(t);const owner=f.launch(['a']);await f.record();await eventually(async()=>(await f.events()).length);
 await writeFile(join(f.root,'refuse'),'unsaved');owner.child.kill('SIGINT');
 await eventually(async()=>(await f.events()).some(e=>e.type==='close'));
 assert.equal((await f.request('/status').then(r=>r.json()))[0].backendRunning,true);
 owner.child.kill('SIGINT');assert.equal((await exited(owner.child))[0],0,owner.stderr);
 const closes=(await f.events()).filter(x=>x.type==='close');assert.equal(closes.length,2);assert.equal(closes[0].options.force,false);assert.equal(closes[1].options.force,true);
});

test('two simultaneous launchers cannot create two owners of the same lease',async t=>{
 const f=await fixture(t);const first=f.launch(['a']),second=f.launch(['a']);
 await f.record();await eventually(async()=>(await f.events()).some(e=>e.type==='create'));
 await delay(100);
 assert.equal((await f.events()).filter(x=>x.type==='create').length,1);
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);
 const codes=await Promise.all([exited(first.child),exited(second.child)]);
 assert(codes.some(x=>x[0]===0));
});

test('initial startup and concurrent HTTP additions never start the same product twice',async t=>{
 const f=await fixture(t);await writeFile(join(f.root,'delay-create'),'hold first creation');
 const owner=f.launch(['a']);await f.record();await eventually(async()=>(await f.events()).some(e=>e.type==='create'));
 const pending=await f.request('/status').then(r=>r.json());
 assert.equal(pending[0].id,'a');assert.equal(pending[0].starting,true);assert.equal(pending[0].backendRunning,null);
 const initialRetry=await f.request('/start',{method:'POST',body:JSON.stringify({ids:['a']})});assert.equal(initialRetry.status,409);
 for(const path of ['/stop','/stop?force=1']){
  const stopped=await f.request(path,{method:'POST'});assert.equal(stopped.status,409);assert.match(await stopped.text(),/a.*未确认已停止/);
  assert.ok((await f.record()).pid);
 }
 assert.equal((await f.events()).filter(x=>x.type==='create').length,1);
 await rm(join(f.root,'delay-create'));
 await eventually(async()=>(await f.request('/status').then(r=>r.json())).some(x=>x.id==='a'&&!x.starting&&x.backendRunning===true));
 await writeFile(join(f.root,'delay-create'),'hold additional creation');
 const addition=f.request('/start',{method:'POST',body:JSON.stringify({ids:['b']})});
 await eventually(async()=>(await f.events()).some(e=>e.type==='create'&&e.id==='b'));
 const duplicate=await f.request('/start',{method:'POST',body:JSON.stringify({ids:['b']})});assert.equal(duplicate.status,409);
 assert.equal((await f.events()).filter(x=>x.type==='create'&&x.id==='b').length,1);
 await rm(join(f.root,'delay-create'));assert.equal((await addition).status,200);
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);assert.equal((await exited(owner.child))[0],0);
});

test('failed force cannot reopen additions or let an older normal close release the lease',async t=>{
 const f=await fixture(t);const owner=f.launch(['a']);await f.record();await eventually(async()=>(await f.events()).length);
 await writeFile(join(f.root,'delay-close'),'hold normal close');await writeFile(join(f.root,'force-fail'),'force refusal');
 const normal=f.request('/stop',{method:'POST'});await eventually(async()=>(await f.events()).some(x=>x.type==='close'));
 assert.equal((await f.request('/stop?force=1',{method:'POST'})).status,409);
 assert.equal((await f.request('/start',{method:'POST',body:JSON.stringify({ids:['a']})})).status,409);
 assert.ok((await f.record()).pid);
 await rm(join(f.root,'delay-close'));assert.equal((await normal).status,409);
 assert.ok((await f.record()).pid,'superseded normal close retains the lease');
 assert.equal((await f.events()).filter(x=>x.type==='ensure').length,0);
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);assert.equal((await exited(owner.child))[0],0);
});

test('concurrent force requests share one product close',async t=>{
 const f=await fixture(t);const owner=f.launch(['a']);await f.record();await eventually(async()=>(await f.events()).length);
 await writeFile(join(f.root,'delay-force'),'hold force close');
 const first=f.request('/stop?force=1',{method:'POST'});await eventually(async()=>(await f.events()).some(x=>x.type==='close'));
 const second=f.request('/stop?force=1',{method:'POST'});await delay(30);
 assert.equal((await f.events()).filter(x=>x.type==='close').length,1);
 await rm(join(f.root,'delay-force'));assert.equal((await first).status,200);assert.equal((await second).status,200);
 assert.equal((await exited(owner.child))[0],0);
});

test('failed initial creation reports a nonzero exit after successful cleanup',async t=>{
 const f=await fixture(t);await writeFile(join(f.root,'fail-create'),'fail before a handle is returned');
 const owner=f.launch(['a']);assert.equal((await exited(owner.child))[0],1);
 assert.match(owner.stderr,/fixture startup failed/);
 await assert.rejects(readFile(join(f.root,'control/controller.json')),{code:'ENOENT'});
});

test('the prepared suite entry works without the owning workspace or app checkouts',async t=>{
 const root=await mkdtemp(join(tmpdir(),'fpl-controller-prepared-'));t.after(()=>rm(root,{recursive:true,force:true}));
 await mkdir(join(root,'scripts'));await mkdir(join(root,'repos/fpl-core/packages/js/runtime'),{recursive:true});
 await copyFile(new URL('../tests/integration/scripts/dev-workshops.mjs',import.meta.url),join(root,'scripts/dev-workshops.mjs'));
 await cp(new URL('../packages/js/runtime/desktop',import.meta.url),join(root,'repos/fpl-core/packages/js/runtime/desktop'),{recursive:true});
 const execute=promisify(execFile),options={cwd:root,env:{PATH:process.env.PATH,FPL_HOT_DEV_CONTROL_ROOT:join(root,'control')},timeout:10000};
 const help=await execute(process.execPath,['scripts/dev-workshops.mjs','--help'],options);assert.match(help.stdout,/--force/);
 const status=await execute(process.execPath,['scripts/dev-workshops.mjs','status'],options);
 assert.deepEqual(JSON.parse(status.stdout),{running:false,applications:[]});
 const stopped=await execute(process.execPath,['scripts/dev-workshops.mjs','stop','--discard'],options);
 assert.deepEqual(JSON.parse(stopped.stdout),{running:false,applications:[]});
 await assert.rejects(readFile(join(root,'control/controller.json')),{code:'ENOENT'});
});

test('terminal shutdown cannot restart or scan providers while the server close callback is held',async t=>{
 const f=await fixture(t,{holdClose:true});const owner=f.launch(['a']);const saved=await f.record();
 await eventually(async()=>(await f.events()).some(e=>e.type==='create'));
 const provider=join(f.root,'repos/a');await mkdir(join(provider,'.runtime'),{recursive:true});await mkdir(join(provider,'scripts'));
 await writeFile(join(provider,'.runtime/local-source.json'),JSON.stringify({application_root:f.root}));
 await writeFile(join(provider,'scripts/local-source.mjs'),`import {appendFileSync} from 'node:fs';appendFileSync(${JSON.stringify(join(f.root,'unexpected-provider-scan'))},'scan');console.log(JSON.stringify({application:{running:false,ready:false}}));`);
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);
 assert.equal(await readFile(join(f.root,'close-callback-held'),'utf8'),'yes');
 await assert.rejects(readFile(join(f.root,'control/controller.json')),{code:'ENOENT'});
 assert.equal(owner.child.exitCode,null,'the real HTTP server is deliberately still alive');
 assert.equal((await f.request('/start',{method:'POST',saved,body:JSON.stringify({ids:['a']})})).status,409);
 for(let i=0;i<2;i++){
  const response=await f.request('/stop?force=1',{method:'POST',saved});
  assert.equal(response.status,409);assert.match(await response.text(),/已完成关闭/);
 }
 assert.equal((await f.events()).filter(x=>x.type==='create').length,1);
 assert.equal((await f.events()).filter(x=>x.type==='close').length,1);
 await assert.rejects(readFile(join(f.root,'unexpected-provider-scan')),{code:'ENOENT'});
});

test('lease finalization fences force and startup, and a failed release permits an explicit retry',async t=>{
 const f=await fixture(t,{holdRelease:true});const owner=f.launch(['a']);await f.record();await eventually(async()=>(await f.events()).some(e=>e.type==='create'));
 await writeFile(join(f.root,'hold-release'),'hold lease release');await writeFile(join(f.root,'fail-release'),'fail first release');
 const stop=f.request('/stop',{method:'POST'});await eventually(()=>readFile(join(f.root,'release-entered'),'utf8'));
 const forced=await f.request('/stop?force=1',{method:'POST'});assert.equal(forced.status,409);assert.match(await forced.text(),/正在完成关闭/);
 assert.equal((await f.request('/start',{method:'POST',body:JSON.stringify({ids:['a']})})).status,409);
 assert.ok((await f.record()).pid);assert.equal((await f.events()).filter(x=>x.type==='close').length,1);
 await rm(join(f.root,'hold-release'));const refused=await stop;assert.equal(refused.status,409);assert.match(await refused.text(),/fixture release failed/);
 assert.ok((await f.record()).pid);await rm(join(f.root,'fail-release'));
 assert.equal((await f.request('/stop',{method:'POST'})).status,200);assert.equal((await exited(owner.child))[0],0);
});
