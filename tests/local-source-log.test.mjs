import test from 'node:test';
import assert from 'node:assert/strict';
import {fstatSync} from 'node:fs';
import {mkdtemp,mkdir,writeFile,readFile,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {pathToFileURL} from 'node:url';
import {setTimeout as delay} from 'node:timers/promises';

async function fixture(t,resolver){
 const root=await mkdtemp(join(tmpdir(),'fpl-local-log-'));
 t.after(()=>rm(root,{recursive:true,force:true}));
 const source=(await readFile(new URL('../packages/js/runtime/desktop/local-source.mjs',import.meta.url),'utf8'))
  .replace("from 'node:fs/promises'","from './fs-probe.mjs'");
 await writeFile(join(root,'local-source.mjs'),source);
 await writeFile(join(root,'development-app.mjs'),`export async function developmentDesktopExecutable(){${resolver}}`);
 await writeFile(join(root,'fs-probe.mjs'),`
  import {open as actualOpen} from 'node:fs/promises';
  export {readFile,lstat,mkdir} from 'node:fs/promises';
  export const handles=[];
  export async function open(...args){const handle=await actualOpen(...args);handles.push({handle,fd:handle.fd});return handle;}
 `);
 const probe=await import(pathToFileURL(join(root,'fs-probe.mjs')).href);
 t.after(async()=>{for(const {handle} of probe.handles)if(handle.fd!==-1)await handle.close()});
 await mkdir(join(root,'desktop'));
 await writeFile(join(root,'go-owner.json'),JSON.stringify({application_id:'dsh-fixture',runtime:'go',embedded_core:true,instance:'isolated'}));
 const receipt={schema_version:1,runtime:'go',service:'dsh-fixture',instance:'isolated',running:true,ready:true,boot_id:'owned-boot',origin:'http://127.0.0.1:34219'};
 const cli=join(root,'cli');
 await writeFile(cli,'#!'+process.execPath+'\nconsole.log('+JSON.stringify(JSON.stringify(receipt))+');',{mode:0o700});
 const manifest=join(root,'runtime.json');
 await writeFile(manifest,JSON.stringify({mode:'embedded',version:2,application:'dsh-fixture',application_binary:cli,
  application_root:root,application_port:34219,web_root:root,environment:{}}),{mode:0o600});
 const calls=[];
 t.mock.method(console,'log',value=>calls.push(value));
 const open=()=>import(pathToFileURL(join(root,'local-source.mjs')).href)
  .then(({runLocalSource})=>runLocalSource({root,applicationId:'dsh-fixture',title:'fixture'},['open','--runtime',manifest]));
 const closed=()=>{
  assert.equal(probe.handles.length,1,'one real desktop log opened');
  assert.equal(probe.handles[0].handle.fd,-1,'parent log FileHandle is closed');
  assert.throws(()=>fstatSync(probe.handles[0].fd),{code:'EBADF'});
 };
 return {root,open,closed,calls};
}

test('local open closes its real log descriptor after synchronous spawn failure',async t=>{
 const f=await fixture(t,'return {};');
 await assert.rejects(f.open(),error=>error.code==='ERR_INVALID_ARG_TYPE');
 f.closed();assert.deepEqual(f.calls,[],'a failed open must not report ready');
});

test('local open closes its real log descriptor after asynchronous spawn failure',async t=>{
 const f=await fixture(t,"return '/definitely-missing/fpl-local-desktop';");
 await assert.rejects(f.open(),error=>error.code==='ENOENT');
 f.closed();assert.deepEqual(f.calls,[],'a failed open must not report ready');
});

test('local open closes only its parent handle while the actual detached child can still write',async t=>{
 const f=await fixture(t,`return ${JSON.stringify(process.execPath)};`);
 await writeFile(join(f.root,'desktop/main.mjs'),`
  import {existsSync,writeFileSync} from 'node:fs';
  import {setTimeout as delay} from 'node:timers/promises';
  for(let i=0;i<200&&!existsSync('parent-closed');i++)await delay(5);
  if(!existsSync('parent-closed'))process.exit(2);
  console.log('local desktop writes after parent descriptor closes');
  writeFileSync('desktop-ready.json',JSON.stringify({url:process.env.FPL_APPLICATION_LOCAL_URL,connected:process.connected===true}));
 `);
 await f.open();f.closed();
 await writeFile(join(f.root,'parent-closed'),'');
 assert.deepEqual(f.calls.map(JSON.parse),[{ready:true,url:'http://127.0.0.1:34219/__desktop/entry'}]);
 let receipt,log='';
 for(let i=0;i<100;i++){
  try{receipt=JSON.parse(await readFile(join(f.root,'desktop-ready.json'),'utf8'));log=await readFile(join(f.root,'desktop/desktop.log'),'utf8');}catch(error){if(error.code!=='ENOENT')throw error;}
  if(receipt&&log.includes('local desktop writes'))break;
  await delay(10);
 }
 assert.deepEqual(receipt,{url:'http://127.0.0.1:34219/__desktop/entry',connected:false});
 assert.match(log,/local desktop writes after parent descriptor closes/);
});
