import test from 'node:test';
import assert from 'node:assert/strict';
import {fstatSync} from 'node:fs';
import {mkdtemp,mkdir,writeFile,readFile,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {pathToFileURL} from 'node:url';
import {setTimeout as delay} from 'node:timers/promises';

async function fixture(t,resolver){
 const root=await mkdtemp(join(tmpdir(),'fpl-native-log-'));
 t.after(()=>rm(root,{recursive:true,force:true}));
 let source=await readFile(new URL('../packages/js/runtime/desktop/native-source.mjs',import.meta.url),'utf8');
 source=source.replace("from 'node:fs/promises'","from './fs-probe.mjs'")
  .replace("from './development-app.mjs'","from './resolver.mjs'");
 for(const name of ['close-window','development-controller','forced-stop']){
  source=source.replace(`from './${name}.mjs'`,`from '${new URL('../packages/js/runtime/desktop/'+name+'.mjs',import.meta.url).href}'`);
 }
 await writeFile(join(root,'native-source.mjs'),source);
 await writeFile(join(root,'resolver.mjs'),`export async function developmentDesktopExecutable(){${resolver}}`);
 await writeFile(join(root,'fs-probe.mjs'),`
  import {open as actualOpen} from 'node:fs/promises';
  export {readFile,mkdir,readdir} from 'node:fs/promises';
  export const handles=[];
  export async function open(...args){const handle=await actualOpen(...args);handles.push({handle,fd:handle.fd});return handle;}
 `);
 const probe=await import(pathToFileURL(join(root,'fs-probe.mjs')).href);
 t.after(async()=>{for(const {handle} of probe.handles)if(handle.fd!==-1)await handle.close()});
 await mkdir(join(root,'scripts'));
 await mkdir(join(root,'desktop'));
 await mkdir(join(root,'.runtime'));
 await writeFile(join(root,'scripts/local-source.mjs'),"console.log(JSON.stringify({ready:true}));");
 const provider=join(root,'provider');
 await writeFile(provider,'#!'+process.execPath+'\nconsole.log(JSON.stringify({running:false}));',{mode:0o700});
 await writeFile(join(root,'.runtime/local-source.json'),JSON.stringify({
  version:2,mode:'embedded',application:'dsh-fixture',application_port:34219,
  application_root:root,application_binary:provider,environment:{},
 }));
 const start=()=>import(pathToFileURL(join(root,'native-source.mjs')).href)
  .then(({startNativeSource})=>startNativeSource({root,product:{id:'fixture',title:'fixture'},options:{desktop:true}}));
 const closed=()=>{
  assert.equal(probe.handles.length,1,'one real desktop log opened');
  assert.equal(probe.handles[0].handle.fd,-1,'parent log FileHandle is closed');
  assert.throws(()=>fstatSync(probe.handles[0].fd),{code:'EBADF'});
 };
 return {root,start,closed};
}

test('desktop resolver rejection closes the real log descriptor',async t=>{
 const f=await fixture(t,"throw new Error('resolver unavailable');");
 await assert.rejects(f.start(),/resolver unavailable/);
 f.closed();
});

test('asynchronous spawn failure closes the real log descriptor',async t=>{
 const f=await fixture(t,"return '/definitely-missing/fpl-desktop-executable';");
 await assert.rejects(f.start(),error=>error.code==='ENOENT');
 f.closed();
});

test('synchronous spawn argument failure closes the real log descriptor',async t=>{
 const f=await fixture(t,'return {};');
 await assert.rejects(f.start(),error=>error.code==='ERR_INVALID_ARG_TYPE');
 f.closed();
});

test('successful desktop keeps IPC and closes only the parent log handle',async t=>{
 const f=await fixture(t,`return ${JSON.stringify(process.execPath)};`);
 await writeFile(join(f.root,'desktop/local-source.mjs'),`
  import {writeFileSync} from 'node:fs';
  writeFileSync('desktop-ready.json',JSON.stringify({ipc:process.connected,url:process.env.FPL_APPLICATION_LOCAL_URL}));
  console.log('desktop writes after parent handle closed');
  process.on('message',value=>{if(value?.type==='fpl:close')process.exit(0)});
 `);
 const controller=await f.start();
 t.after(()=>controller.close());
 f.closed();
 let receipt;
 for(let i=0;i<100;i++){
  try{receipt=JSON.parse(await readFile(join(f.root,'desktop-ready.json'),'utf8'));break}catch(error){if(error.code!=='ENOENT')throw error}
  await delay(10);
 }
 assert.deepEqual(receipt,{ipc:true,url:'http://127.0.0.1:34219/__desktop/entry'});
 let log='';
 for(let i=0;i<100&&!log.includes('desktop writes after parent handle closed');i++){
  log=await readFile(join(f.root,'.runtime/source-development/desktop.log'),'utf8');
  if(!log.includes('desktop writes after parent handle closed'))await delay(10);
 }
 assert.match(log,/desktop writes after parent handle closed/);
 assert.equal(controller.desktopRunning,true);
 await controller.close();
 assert.equal(controller.closed,true);
 assert.equal(controller.backendRunning,false);
});
