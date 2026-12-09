import {createRequire} from 'node:module';
import {readFile,realpath} from 'node:fs/promises';
import {resolve,join} from 'node:path';
import {homedir} from 'node:os';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {createHash} from 'node:crypto';
const workspace=resolve(import.meta.dirname,'../../../..');
const {test,expect,_electron}=createRequire(resolve(workspace,'repos/video-editor/web/package.json'))('@playwright/test');
const run=promisify(execFile),sha=b=>createHash('sha256').update(b).digest('hex');
const kinds={
 'thought-workshop':{heading:'我的知识库',list:'/v1/thought-workshop/knowledge-bases'},
 'presentation-workshop':{heading:'我的演示文稿',list:'/v1/presentation-workshop/projects'},
 'video-editor':{heading:'我的视频剪辑工程',list:'/v1/video-editor/projects'},
};
for(const id of (process.env.FPL_RELOCATION_APPS||'thought-workshop').split(',')){
 test(id+' source and normal App use the same retained Library account',async({page},info)=>{
  info.annotations.push({type:'twp',description:'library-relocation.'+id});
  const repo=resolve(workspace,'repos',id),runtime=resolve(repo,'.runtime/local-source.json'),q=JSON.parse(await readFile(runtime,'utf8'));
  expect(await realpath(q.application_root)).toBe(join(homedir(),'Library/Application Support/FPL','dsh-'+id));
  const installation=JSON.parse(await readFile(resolve(q.application_root,'go-installation.json'),'utf8'));
  const owner=JSON.parse(await readFile(resolve(q.application_root,'go-owner.json'),'utf8'));
  const publication=JSON.parse(await readFile(resolve(q.application_root,'application-source-publication.json'),'utf8'));
  const base='http://127.0.0.1:'+q.application_port;
  const report={application:id,dataRoot:q.application_root,instance:owner.instance_id||owner.instance,binarySHA256:sha(await readFile(q.application_binary)),checks:[],errors:[],httpErrors:[],modelsCalled:0};
  const track=p=>{p.on('pageerror',e=>report.errors.push(e.message));p.on('response',r=>{if(r.status()>=400&&new URL(r.url()).pathname.startsWith('/v1/'))report.httpErrors.push({status:r.status(),path:new URL(r.url()).pathname.replace(/[a-f0-9-]{20,}/g,'<id>')})});p.on('request',r=>{if(r.method()==='POST'&&/generations|assistant-turns|executions/.test(r.url()))report.modelsCalled++})};
  const api=(p,path)=>p.evaluate(async path=>{const r=await fetch(path);if(!r.ok)throw Error(path+' '+r.status);return r.json()},path);
  const enter=async(p,navigate=true)=>{track(p);if(navigate)await p.goto(base+'/__desktop/entry');await p.getByRole('button',{name:'本地进入',exact:true}).click();await expect(p.getByRole('heading',{name:kinds[id].heading,exact:true})).toBeVisible();const me=await api(p,'/v1/auth/me');expect(me.user.id).toBe(installation.account_id);return api(p,kinds[id].list)};
  const closeSession=async p=>p.evaluate(async application=>{const me=await(await fetch('/v1/auth/me')).json(),r={scope:JSON.stringify([application,me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:r}));await Promise.all(r.pending)},q.application);
  const status=async()=>JSON.parse((await run(process.execPath,[resolve(repo,'scripts/local-source.mjs'),'status'],{cwd:repo})).stdout).application;
  let electron,closed=false;
  try{
   let sourceList;
   await test.step('Source local entry retains account, projects and original bytes in Library',async()=>{
    sourceList=await enter(page);report.projectListSHA256=sha(Buffer.from(JSON.stringify(sourceList)));report.projectCount=(sourceList.items||sourceList).length;expect(report.projectCount).toBeGreaterThan(0);
    const original=publication.Originals.find(x=>x.ByteSize>0&&x.ByteSize<8*1024*1024);expect(original).toBeTruthy();const originalResult=await page.evaluate(async asset=>{const r=await fetch('/v1/files/'+asset+'/content');if(!r.ok)throw Error('original '+r.status);return Array.from(new Uint8Array(await r.arrayBuffer()))},original.AssetID);expect(sha(Buffer.from(originalResult))).toBe(original.ContentSHA256);report.original={bytes:originalResult.length,sha256:original.ContentSHA256};
    if(id==='thought-workshop'){expect(await api(page,'/v1/thought-workshop/source-recovery')).toEqual({pending_uploads:6,preserved_unknown:6,replayed:false});const book=(sourceList.items||sourceList).find(x=>!x.title.startsWith('本机迁入验收'));const notes=await api(page,'/v1/thought-workshop/notes?knowledge_base_id='+encodeURIComponent(book.id)+'&limit=100');const note=notes.items.find(x=>x.kind!=='multitable');await page.goto(base+'/apps/thought-workshop/knowledge-bases/'+note.knowledge_base_id+'/documents/'+note.id);await expect(page.getByLabel('笔记标题',{exact:true})).toBeVisible();await expect(page.locator('.thought-save-state')).toContainText('已保存');}
    await info.attach('source-retained-account',{body:await page.screenshot({fullPage:true}),contentType:'image/png'});await closeSession(page);await page.goto('about:blank');report.checks.push('source account, list, original digest and preserved unknown results');
   });
   await test.step('Normal App entry starts the same Library instance and retains the same list',async()=>{
    const env={...process.env,FPL_APPLICATION_RUNTIME:runtime};delete env.ELECTRON_RUN_AS_NODE;delete env.FPL_APPLICATION_LOCAL_URL;delete env.FPL_APPLICATION_LOCAL_STATE;
    electron=await _electron.launch({executablePath:createRequire(resolve(repo,'desktop/package.json'))('electron'),args:[resolve(repo,'desktop/main.mjs')],cwd:repo,env,timeout:60000});
    const p=await electron.firstWindow();const appList=await enter(p,false);expect(appList).toEqual(sourceList);await info.attach('normal-app-retained-account',{body:await p.screenshot({fullPage:true}),contentType:'image/png'});
    const running=await status();expect(running.ready).toBe(true);expect(running.instance).toBe(owner.instance_id||owner.instance);report.sameInstance=true;
    const exited=electron.waitForEvent('close',{timeout:220000});await electron.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].close());await exited;closed=true;expect((await status()).running).toBe(false);report.checks.push('normal App shares exact account and data, closes through public stop');
   });
   await test.step('Source restart retains the adopted root without replay or model calls',async()=>{
    await run(process.execPath,[resolve(repo,'scripts/local-source.mjs'),'start'],{cwd:repo});expect((await status()).ready).toBe(true);expect(report.errors).toEqual([]);expect(report.httpErrors).toEqual([]);expect(report.modelsCalled).toBe(0);report.checks.push('source public restart, zero model calls and no unexpected API errors');
   });
  }finally{
   if(electron&&!closed)await electron.close().catch(()=>{});
   await run(process.execPath,[resolve(repo,'scripts/local-source.mjs'),'start'],{cwd:repo}).catch(()=>{});
   await info.attach('library-adoption-report',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});
  }
 });
}
