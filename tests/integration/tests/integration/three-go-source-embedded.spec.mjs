import {createRequire} from 'node:module';
import {readFile} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {resolve} from 'node:path';
import {createHash} from 'node:crypto';
const root=resolve(import.meta.dirname,'../..');
const {test,expect,_electron}=createRequire(resolve(root,'repos/video-editor/web/package.json'))('@playwright/test');
const execute=promisify(execFile),sha=x=>createHash('sha256').update(x).digest('hex');
const definitions=[['video-editor','我的视频剪辑工程'],['presentation-workshop','我的演示文稿'],['thought-workshop','我的知识库']];

test('original account workshops run independently with their preserved history',async({browser},info)=>{
 info.annotations.push({type:'twp',description:'three-go-source-embedded.independence'});
 const apps=[],windows=[],report={checks:[],applications:[],pageErrors:[],externalRequests:[],modelsCalled:0};
 const track=(a,page)=>{page.on('pageerror',e=>report.pageErrors.push({application:a.name,error:e.message}));page.on('request',r=>{const u=new URL(r.url());if(/^https?:/.test(u.protocol)&&u.origin!==a.base)report.externalRequests.push({application:a.name,origin:u.origin});if(r.method()==='POST'&&/\/(generation-batches|image-generations|video-generations|audio-generations)/.test(u.pathname))report.modelsCalled++})};
 const cli=async(a,action)=>JSON.parse((await execute(process.execPath,[resolve(a.repo,'scripts/application.mjs'),action],{cwd:root,timeout:240000})).stdout).application;
 const get=async(a,path)=>{const r=await a.context.request.get(a.base+path);expect(r.status(),a.name+' '+path).toBe(200);return r};
 const closeSession=async(a,page)=>{if(!page||page.isClosed()||!page.url().startsWith(a.base))return;await page.evaluate(async application=>{const response=await fetch('/v1/auth/me');if(response.status===401)return;if(!response.ok)throw Error('cannot verify test editor owner');const me=await response.json(),request={scope:JSON.stringify([application,me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));await Promise.all(request.pending)},a.q.application)};
 const account=async a=>(await(await get(a,'/v1/auth/me')).json()).user.id;
 const enter=async(a,page,navigate=true)=>{if(navigate)await page.goto(a.base+'/__desktop/entry');await page.getByRole('button',{name:'本地进入',exact:true}).click();await expect(page.getByRole('heading',{name:a.heading,exact:true})).toBeVisible();await expect(page.getByRole('button',{name:/^打开(?:\s|$)/}).first()).toBeVisible()};
 try{
  await test.step('Open all three original accounts and verify model and history continuity',async()=>{
   for(const [name,heading] of definitions){
    const repo=resolve(root,'repos',name),manifest=resolve(repo,'.runtime/local-source.json'),q=JSON.parse(await readFile(manifest,'utf8'));
    expect(q.version).toBe(2);expect(q.mode).toBe('embedded');expect(Object.keys(q).filter(k=>k.startsWith('core_'))).toEqual([]);
    const baseline=JSON.parse(await readFile(resolve(root,'.runtime/go-migration/2026-12-03/three-app-runtime/reports',name+'-pre-embedded-baseline.json'),'utf8'));
    const owner=JSON.parse(await readFile(resolve(q.application_root,'go-owner.json'),'utf8'));expect(owner.embedded_core).toBe(true);
    const a={name,heading,repo,manifest,q,base:`http://127.0.0.1:${q.application_port}`};apps.push(a);await cli(a,'start');a.initial=await cli(a,'status');expect(a.initial.ready).toBe(true);
    a.context=await browser.newContext();a.page=await a.context.newPage();track(a,a.page);
    await enter(a,a.page);a.account=await account(a);expect(sha(a.account)).toBe(baseline.accountSHA256);
    const catalog=await(await get(a,'/v1/core/model-providers')).json();expect(catalog.providers).toEqual(baseline.modelCatalog.providers);expect(catalog.suppliers).toEqual(baseline.modelCatalog.suppliers);expect(catalog.default_model_ids).toEqual(baseline.modelCatalog.default_model_ids);
    const library=await(await get(a,name==='thought-workshop'?'/v1/thought-workshop/knowledge-bases':`/v1/${name}/projects`)).json();const old=baseline.library.items||baseline.library,current=library.items||library;for(const x of old)expect(current.some(y=>y.id===x.id)).toBe(true);
    const provider=JSON.parse(await readFile(resolve(q.application_root,'application-source-publication.json'),'utf8')),original=provider.Originals.find(x=>x.ByteSize>0&&x.ByteSize<8*1024*1024);expect(original).toBeTruthy();expect(sha(await(await get(a,`/v1/files/${original.AssetID}/content`)).body())).toBe(original.ContentSHA256);
    if(name==='thought-workshop')expect(await(await get(a,'/v1/thought-workshop/source-recovery')).json()).toEqual({pending_uploads:6,preserved_unknown:6,replayed:false});
    const skills=await(await get(a,'/v1/core/integrations/skills')).json();expect(skills.items).toHaveLength(43);let skillFiles=0;
    for(const skill of skills.items){const path='/v1/core/integrations/skills/'+encodeURIComponent(skill.id)+'/versions',versions=await(await get(a,path)).json();expect(versions.length).toBe(skill.version_count);for(const version of versions){const files=await(await get(a,path+'/'+encodeURIComponent(version.version)+'/files')).json();expect(files.files.length).toBe(version.file_count);expect(files.files.reduce((sum,f)=>sum+f.size,0)).toBe(version.expanded_bytes);skillFiles+=files.files.length}}
    expect(skillFiles).toBe(1018);
    const sockets=(await execute('/usr/sbin/lsof',['-nP','-a','-p',String(a.initial.pid),'-iTCP','-Fn'])).stdout.split('\n').filter(x=>x.startsWith('n'));expect(sockets.length).toBeGreaterThan(0);for(const socket of sockets)expect(socket.startsWith('n127.0.0.1:'+q.application_port)).toBe(true);
    report.applications.push({name,accountSHA256:sha(a.account),binarySHA256:sha(await readFile(q.application_binary)),webSHA256:sha(await readFile(resolve(q.web_root,'.vite/manifest.json'))),sourceProjects:old.length,modelProviders:catalog.providers.length,skills:skills.items.length,skillFiles,singleApplicationPort:true});await info.attach(name+'-original-embedded',{body:await a.page.screenshot(),contentType:'image/png'});
   }
   expect(new Set(apps.map(a=>a.account)).size).toBe(1);report.checks.push('same original account, model catalogue, original projects, full original bytes and all 43 Skills/1018 files in all three embedded stores');
  });
  await test.step('Stop and restart Video while other original-account services and sessions stay intact',async()=>{
   const [video,...others]=apps;await closeSession(video,video.page);await video.page.goto('about:blank');await cli(video,'stop');expect((await cli(video,'status')).running).toBe(false);
   for(const a of others){const status=await cli(a,'status');expect(status.ready).toBe(true);expect(status.boot_id).toBe(a.initial.boot_id);expect(await account(a)).toBe(a.account)}
   await cli(video,'start');await enter(video,video.page);expect(await account(video)).toBe(video.account);report.checks.push('one original-account workshop exited/restarted without changing the other two boots or sessions');
  });
  await test.step('Open three original-account Electron windows concurrently and close each backend independently',async()=>{
   for(const a of apps){await closeSession(a,a.page);await a.page.goto('about:blank');a.beforeDesktop=await cli(a,'status');const env={...process.env,...a.q.environment,FPL_APPLICATION_LOCAL_URL:a.base+'/__desktop/entry',FPL_APPLICATION_LOCAL_STATE:info.outputPath(a.name+'-profile'),FPL_APPLICATION_RUNTIME:a.manifest};delete env.ELECTRON_RUN_AS_NODE;
    const electron=await _electron.launch({executablePath:createRequire(resolve(a.repo,'desktop/package.json'))('electron'),args:[resolve(a.repo,'desktop/local-source.mjs')],cwd:a.repo,env,timeout:30000});const native={a,electron,closed:false};windows.push(native);const page=await electron.firstWindow();native.page=page;track(a,page);await enter(a,page,false);expect(await page.evaluate(async()=>(await(await fetch('/v1/auth/me')).json()).user.id)).toBe(a.account);await info.attach(a.name+'-original-native',{body:await page.screenshot(),contentType:'image/png'});
   }
   for(let i=0;i<windows.length;i++){const w=windows[i],done=w.electron.waitForEvent('close',{timeout:120000});await w.electron.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].close());await done;w.closed=true;expect((await cli(w.a,'status')).running).toBe(false);for(const other of windows.slice(i+1)){const status=await cli(other.a,'status');expect(status.ready).toBe(true);expect(status.boot_id).toBe(other.a.beforeDesktop.boot_id)}}
   report.checks.push('three simultaneous original-account native windows closed via the save protocol and stopped only their own backends');
  });
  expect(report.pageErrors).toEqual([]);expect(report.externalRequests).toEqual([]);expect(report.modelsCalled).toBe(0);
 }finally{
  for(const w of windows)if(!w.closed){await closeSession(w.a,w.page).catch(()=>{});await w.electron.close().catch(()=>{})}
  for(const a of apps){await closeSession(a,a.page).catch(()=>{});await a.page?.goto('about:blank').catch(()=>{});await cli(a,'start');await a.context?.close()}
  await info.attach('original-single-process-acceptance',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});
 }
});
