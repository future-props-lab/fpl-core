import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,mkdir,writeFile,readFile,rm,chmod,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {LocalService} from '../lib/lifecycle.js';
import {RuntimeManager} from '../lib/runtime-manager.js';
async function fixture(t) {
 const root=await realpath(await mkdtemp(join(tmpdir(),'fpl-native-cli-'))),data=join(root,'data'),binary=join(root,'provider');await mkdir(data);
 t.after(()=>rm(root,{recursive:true,force:true}));
 const options={id:'dsh-fixture',endpoint:'http://127.0.0.1:19398',nativeGo:{executable:binary,dataRoot:data},installation:pathToFileURL(join(root,'unused.json')),keepRunningOnDispose:true};
 await writeFile(binary,`#!${process.execPath}
import {readFileSync,writeFileSync,appendFileSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {join} from 'node:path';
const base=${JSON.stringify(root)},action=process.argv[2],args=process.argv.slice(3);
appendFileSync(join(base,'trace'),JSON.stringify({action,args})+'\\n');
let override={};try{override=JSON.parse(readFileSync(join(base,'override'),'utf8'));}catch{}
let running=false;try{running=readFileSync(join(base,'running'),'utf8')==='true';}catch{}
if(action==='start')running=true;
if(action==='stop'&&override.blocked){process.stderr.write('editor_not_saved');process.exit(1);}
if(action==='stop')running=false;
writeFileSync(join(base,'running'),String(running));
const state={schema_version:1,service:'dsh-fixture',runtime:'go',instance:'stable',boot_id:running?'boot':'',data_root_sha256:createHash('sha256').update(args[args.indexOf('--data-root')+1]).digest('hex'),version:'fixture',pid:running?123:0,origin:running?'http://127.0.0.1:19398':'',running,ready:running,...override};
process.stdout.write(JSON.stringify(state));
`);await chmod(binary,0o700);
 return {root,data,options,override:value=>writeFile(join(root,'override'),JSON.stringify(value)),trace:async()=>readFile(join(root,'trace'),'utf8').then(s=>s.trim().split('\n').map(JSON.parse),()=>[])};
}
test('explicit Go control delegates JSON start/status/stop/resume with owned root; stop has no port or web flags',async t=>{
 const f=await fixture(t),service=new LocalService(f.options);assert.deepEqual(await f.trace(),[]);
 await service.start();assert.equal((await service.nativeStatus()).running,true);await service.resume();await service.stop();
 assert.equal((await service.nativeStatus()).running,false);
 const calls=await f.trace();assert.deepEqual(calls.map(c=>c.action),['start','status','resume','stop','status']);
 assert.deepEqual(calls[3].args,['--data-root',f.data]);assert(!calls.some(c=>c.action==='init'||c.action==='upgrade'));
});
test('Go control rejects foreign service/root/origin and malformed stopped states',async t=>{
 const f=await fixture(t);
 for(const bad of [{service:'dsh-other'},{data_root_sha256:'0'.repeat(64)},{origin:'http://127.0.0.1:19999'},{runtime:'python'},{schema_version:2}]){
  await f.override(bad);await assert.rejects(new LocalService(f.options).start(),e=>e.code==='native_control_invalid');
 }
 await f.override({running:false,ready:false,pid:123,origin:'',boot_id:''});await assert.rejects(new LocalService(f.options).nativeStatus(),e=>e.code==='native_control_invalid');
});
test('running but unready keeps provider state and never invokes a fallback/stop',async t=>{
 const f=await fixture(t);await f.override({ready:false});const service=new LocalService(f.options);
 await assert.rejects(service.start(),e=>e.code==='native_not_ready'&&e.state.running);
 assert.deepEqual((await f.trace()).map(c=>c.action),['start']);
 assert.equal((await service.nativeStatus()).running,true);
});
test('native stop refusal is retained, explicit resume and stop remain available',async t=>{
 const f=await fixture(t),service=new LocalService(f.options);await service.start();await f.override({blocked:true});
 await assert.rejects(service.stop(),e=>e.code==='native_command_failed');assert((await service.nativeStatus()).running);
 await f.override({});await service.resume();await service.stop();assert(!(await service.nativeStatus()).running);
});
test('missing root is not initialized and managed:false issues no process command',async t=>{
 const f=await fixture(t);await assert.rejects(new LocalService({...f.options,nativeGo:{...f.options.nativeGo,dataRoot:join(f.root,'absent')}}).start(),e=>e.code==='ENOENT');assert.deepEqual(await f.trace(),[]);
 const service=new LocalService({...f.options,manageService:false});await service.start();await service.stop();assert.deepEqual(await f.trace(),[]);
 assert.throws(()=>new LocalService({...f.options,serviceDirectory:f.root}),/不能混用/);
});
test('manager registers lazily, disable detaches, explicit stop after re-registration still uses provider CLI',async t=>{
 const f=await fixture(t),manager=new RuntimeManager(join(f.root,'.runtime'));const handle=manager.register(f.options);
 assert.deepEqual(await f.trace(),[]);assert.equal((await manager.configuration(f.options.id)).credentialFile,join(f.data,'plugin.json'));await handle.start();await handle.dispose();assert.deepEqual((await f.trace()).map(c=>c.action),['start']);
 const replacement=manager.register(f.options);await replacement.stop();assert.equal((await replacement.nativeStatus()).running,false);
 await assert.rejects(manager.providerCommand(f.options.id,['connect-core']),e=>e.code==='native_contract_unavailable');
 await replacement.dispose();await manager.dispose();
});
test('a never-started provider may report an empty stopped version, but running versions remain required',async t=>{
 const f=await fixture(t);await f.override({version:''});const service=new LocalService(f.options);
 assert.equal((await service.nativeStatus()).running,false);
 await assert.rejects(service.start(),e=>e.code==='native_control_invalid');
});
