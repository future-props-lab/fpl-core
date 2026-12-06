import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,mkdir,writeFile,readFile,rm,access,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';import {join} from 'node:path';import {pathToFileURL} from 'node:url';
import {RuntimeManager} from '../.runtime/hub/app/runtime-manager.js';
async function fixture(t,blocked=false){
 const root=await realpath(await mkdtemp(join(tmpdir(),'hub-uninstall-')));t.after(()=>rm(root,{recursive:true,force:true}));
 const id='dsh-thought-workshop',hash='a'.repeat(64),directory=join(root,'services',id,hash),data=join(root,'data');
 await mkdir(join(directory,'scripts'),{recursive:true});await mkdir(join(root,'records'));await mkdir(data);
 await writeFile(join(data,'kept.txt'),'persistent content');await writeFile(join(directory,'scripts/application.mjs'),"console.log('stopped');\n");
 await writeFile(join(root,'records',id+'.json'),JSON.stringify({directory,sha256:hash,version:'test'}),{mode:0o600});
 const manager=new RuntimeManager(root);manager.dataRoot=async()=>data;
 const handle=manager.register({id,endpoint:'http://127.0.0.1:19363',installation:pathToFileURL(join(root,'unused.json'))});handle.start=async()=>{};
 const calls=[];manager.providerCommand=async(_id,args)=>{calls.push(args);return {stdout:JSON.stringify(args.includes('finish')?{phase:blocked?'blocked':'ready',blockers:blocked?[{kind:'unknown'}]:[]}:{phase:'saving'}),stderr:''};};
 return{manager,id,directory,data,root,calls};
}
test('a blocked provider receipt preserves code and data and resumes editing',async t=>{
 const f=await fixture(t,true);await assert.rejects(f.manager.uninstall(f.id,async()=>{throw new Error('must not close');}),e=>e.code==='uninstall_blocked');
 await access(f.directory);assert.equal(await readFile(join(f.data,'kept.txt'),'utf8'),'persistent content');
 assert.ok(f.calls.some(args=>args.includes('resume')));
});
test('removal follows provider proof and preserves data plus recovery marker',async t=>{
 const f=await fixture(t);let closed=false;await f.manager.uninstall(f.id,async()=>{closed=true;});
 assert.equal(closed,true);await assert.rejects(access(f.directory),{code:'ENOENT'});
 assert.equal(await readFile(join(f.data,'kept.txt'),'utf8'),'persistent content');
 const operation=JSON.parse(await readFile(join(f.root,'operations',f.id+'-uninstall.json'),'utf8'));assert.equal(operation.phase,'complete');
 const retained=JSON.parse(await readFile(join(f.root,'records',f.id+'-retained.json'),'utf8'));assert.equal(retained.operation,operation.id);
});
test('restart completes a proven partial removal without starting the provider',async t=>{
 const f=await fixture(t);
 const record=JSON.parse(await readFile(join(f.root,'records',f.id+'.json'),'utf8'));
 await mkdir(join(f.root,'operations'),{recursive:true});
 await writeFile(join(f.root,'operations',f.id+'-uninstall.json'),JSON.stringify({id:'interrupted-operation',phase:'removing',record}),{mode:0o600});
 await rm(f.directory,{recursive:true});await rm(join(f.root,'records',f.id+'.json'));
 f.manager.providerCommand=async()=>{throw new Error('must not restart after stop proof');};
 await f.manager.recoverUninstall(f.id);
 assert.equal(await readFile(join(f.data,'kept.txt'),'utf8'),'persistent content');
 const retained=JSON.parse(await readFile(join(f.root,'records',f.id+'-retained.json'),'utf8'));
 assert.equal(retained.operation,'interrupted-operation');
 const operation=JSON.parse(await readFile(join(f.root,'operations',f.id+'-uninstall.json'),'utf8'));
 assert.equal(operation.phase,'complete');
});
