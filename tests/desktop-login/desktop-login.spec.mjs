import {createRequire} from 'node:module';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {readFile,mkdir} from 'node:fs/promises';
import {fileURLToPath} from 'node:url';
import {resolve} from 'node:path';
import {createHash} from 'node:crypto';
const core=fileURLToPath(new URL('../../',import.meta.url)),workspace=resolve(core,'../..');
const {test,expect,_electron}=createRequire(resolve(core,'web/package.json'))('@playwright/test');
const execute=promisify(execFile);
const definitions=[['visual-workshop','fpl-visual',18561,'视觉创作工坊'],['video-editor','fpl-video',18562,'视频剪辑工坊'],['presentation-workshop','fpl-presentation',18563,'演示工坊'],['thought-workshop','fpl-thought',18564,'思绪工坊']];
test('shared local entry preserves workshop brands, responsive themes and fresh local login',async({browser},info)=>{
 info.annotations.push({type:'twp',description:'desktop-login.presentation'});
 const parent=resolve(core,'.local/login-ui/workspaces',`${Date.now()}-${process.pid}`);await mkdir(parent,{recursive:true,mode:0o700});
 const report={scope:'isolated fresh workspaces; UI and local entry only, not original history migration',modelsCalled:0,externalRequests:[],pageErrors:[],workshops:[],stopErrors:[]};
 const apps=[];
 const shot=async(page,name)=>{await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));await info.attach(name,{body:await page.screenshot({fullPage:true,animations:'disabled'}),contentType:'image/png'})};
 try{
  for(const [repo,binaryName,port,title] of definitions){
   const q=JSON.parse(await readFile(resolve(workspace,'repos',repo,'.runtime/local-source.json'),'utf8'));
   const root=resolve(parent,repo),binary=resolve(workspace,'.runtime/login-ui/bin',binaryName),base=`http://127.0.0.1:${port}`;
   const env=repo==='visual-workshop'?{...process.env,FPL_RESOURCE_LIBRARY_ROOT:q.resource_root||'',FPL_MEDIA_ENGINE_PYTHON:q.media_python,FPL_MEDIA_ENGINE_SCRIPT:q.media_script,FPL_MEDIA_ENGINE_TOOL_DIRECTORY:q.media_tools}:{...process.env,...q.environment};
   const cli=async action=>{const args=[action,'--data-root',root];if(action==='init')args.push('--port',String(port));if(action==='start')args.push('--port',String(port),'--web-root',q.web_root,'--desktop-entry');const r=await execute(binary,args,{env,timeout:120000,maxBuffer:1<<20});return r.stdout.trim()?JSON.parse(r.stdout):null};
   const context=await browser.newContext({viewport:{width:1280,height:820},colorScheme:'light'}),page=await context.newPage();
   const app={repo,root,binary,base,env,cli,context,page,started:false};apps.push(app);
   page.on('pageerror',e=>report.pageErrors.push(`${repo}: ${e.message}`));page.on('request',r=>{const u=new URL(r.url());if(u.protocol==='http:'||u.protocol==='https:'){if(u.origin!==base)report.externalRequests.push(u.origin);if(r.method()==='POST'&&/generation-batches|image-generations|video-generations|audio-generations/.test(u.pathname))report.modelsCalled++}});
   await test.step(`${title}: real executable and brand, light/dark desktop and narrow entry`,async()=>{
    await cli('init');expect((await cli('start')).ready).toBe(true);app.started=true;
    await page.goto(base+'/__desktop/entry');await expect(page.getByRole('heading',{name:title,exact:true})).toBeVisible();await expect(page.getByRole('button',{name:'本地进入',exact:true})).toBeEnabled();
    await expect(page.locator('.story')).toBeVisible();await expect(page.locator('.problem')).toBeHidden();await expect(page.locator('body')).not.toContainText('工作空间');await expect(page.getByText('使用本机账号',{exact:true})).toBeVisible();
    await expect.poll(()=>page.locator('.story .workshop-icon').evaluate(img=>img.complete&&img.naturalWidth>0)).toBe(true);
    await shot(page,repo+'-light-desktop');
    await page.emulateMedia({colorScheme:'dark'});await shot(page,repo+'-dark-desktop');
    await page.setViewportSize({width:390,height:844});await page.emulateMedia({colorScheme:'light'});await expect(page.locator('.story')).toBeHidden();await expect(page.locator('.mobile-art')).toBeVisible();
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);await shot(page,repo+'-narrow');
   });
   if(repo==='visual-workshop'){
    await test.step('Real backend outage shows an actionable error and the same page recovers after restart',async()=>{
     expect((await cli('stop')).running).toBe(false);app.started=false;
     await page.getByRole('button',{name:'本地进入',exact:true}).click();await expect(page.getByRole('alert')).toContainText('连接暂时中断');await expect(page.getByRole('button',{name:'本地进入',exact:true})).toBeEnabled();await shot(page,'visual-local-entry-retry');
     expect((await cli('start')).ready).toBe(true);app.started=true;
    });
    await test.step('Existing native Visual shell renders the shared entry before login',async()=>{
     const state=resolve(parent,'native-visual-profile');await mkdir(state,{mode:0o700});const nativeEnv={...env,FPL_VISUAL_LOCAL_URL:base+'/__desktop/entry',FPL_VISUAL_LOCAL_STATE:state};delete nativeEnv.ELECTRON_RUN_AS_NODE;
     const electron=await _electron.launch({executablePath:createRequire(resolve(workspace,'repos/visual-workshop/desktop/package.json'))('electron'),args:[resolve(workspace,'repos/visual-workshop/desktop/local-source.mjs')],env:nativeEnv,timeout:30000});
     try{const window=await electron.firstWindow();await expect(window.getByRole('heading',{name:title,exact:true})).toBeVisible();await expect(window.locator('.story')).toBeVisible();await shot(window,'visual-native-window-login');const closed=electron.waitForEvent('close',{timeout:30000});await electron.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].close());await closed;}finally{await electron.close().catch(()=>{})}
    });
   }
   await test.step(`${title}: an expired page challenge is replaced on explicit enter and goes to the application home`,async()=>{
    const cookie=(await context.cookies()).find(c=>c.name.endsWith('_login_state'));expect(cookie).toBeTruthy();await context.addCookies([{...cookie,value:'expired-page-challenge'}]);
    const challenge=page.waitForResponse(r=>new URL(r.url()).pathname==='/__desktop/challenge');await page.getByRole('button',{name:'本地进入',exact:true}).click();expect((await challenge).status()).toBe(200);
    await page.waitForURL(base+'/apps/'+repo);await expect(page.getByRole('heading',{name:{'visual-workshop':'我的创作项目','video-editor':'我的视频剪辑工程','presentation-workshop':'我的演示文稿','thought-workshop':'我的知识库'}[repo],exact:true})).toBeVisible();const me=await context.request.get(base+'/v1/auth/me');expect(me.status()).toBe(200);const identity=await me.json();expect(identity.user.id).toBeTruthy();
    report.workshops.push({repo,title,binarySHA256:createHash('sha256').update(await readFile(binary)).digest('hex'),enteredHome:true,accountSHA256:createHash('sha256').update(identity.user.id).digest('hex'),expiredPageRecovered:true});
    const detail={scope:JSON.stringify(['dsh-'+repo,identity.user.id]),pending:[]};await page.evaluate(async request=>{window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));await Promise.all(request.pending)},detail);
    await page.goto('about:blank');
   });
  }
  expect(report.externalRequests).toEqual([]);expect(report.pageErrors).toEqual([]);expect(report.modelsCalled).toBe(0);
 }finally{
  for(const a of apps.reverse()){await a.page.goto('about:blank').catch(()=>{});if(a.started){try{expect((await a.cli('stop')).running).toBe(false)}catch(e){report.stopErrors.push({repo:a.repo,error:String(e.message)})}}await a.context.close()}
  await info.attach('local-entry-verification',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});expect(report.stopErrors).toEqual([]);
 }
});
