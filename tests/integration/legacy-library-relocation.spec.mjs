import {createRequire} from 'node:module';
import {spawn,execFile} from 'node:child_process';
import {readFile,mkdir} from 'node:fs/promises';
import {promisify} from 'node:util';
import {resolve,join} from 'node:path';
import {homedir} from 'node:os';
import {createHash} from 'node:crypto';
const workspace=resolve(import.meta.dirname,'../../../..'),run=promisify(execFile),sha=s=>createHash('sha256').update(s).digest('hex');
const {test,expect,_electron}=createRequire(resolve(workspace,'repos/video-editor/web/package.json'))('@playwright/test');
for(const id of (process.env.FPL_LEGACY_LIBRARY_APPS||'galgame-workshop').split(',')){
 test(id+' original independent account uses Library from source and normal App',async({page},info)=>{
  info.annotations.push({type:'twp',description:'legacy-library-relocation.'+id});
  const repo=resolve(workspace,'repos',id),root=join(homedir(),'Library/Application Support/FPL','dsh-'+id),baseline=JSON.parse(await readFile(resolve(workspace,'.runtime/library-relocation',id,'legacy-account-baseline.json'),'utf8'));
  const sourcePort=id==='galgame-workshop'?19764:19765,api='/v1/'+id+'/projects',control=resolve(workspace,'.runtime/library-relocation',id,'dev-control');await mkdir(control,{recursive:true,mode:0o700});
  const env={...process.env,FPL_HOT_DEV_CONTROL_ROOT:control};delete env.ELECTRON_RUN_AS_NODE;delete env.FPL_DESKTOP_STATE_ROOT;
  const report={application:id,root,checks:[],errors:[],modelsCalled:0};let source,app,closed=false,output='';
  const track=p=>{p.on('pageerror',e=>report.errors.push(e.message));p.on('request',r=>{if(r.method()==='POST'&&/generations|tasks\/submit|assistant-turns|executions/.test(r.url()))report.modelsCalled++})};
  const inspect=async p=>{
   const state=await p.evaluate(async path=>{const get=async url=>{const r=await fetch(url);if(!r.ok)throw Error(url+' '+r.status);return r.json()};return {me:await get('/v1/auth/me'),core:await get('/v1/core/identity/me'),projects:await get(path)}},api);
   expect(sha(state.me.user.id)).toBe(baseline.business_owner_sha256);expect(sha(state.core.account.id)).toBe(baseline.account_sha256);return state.projects;
  };
  try{
   await test.step('Source launcher opens the retained Library account with original projects',async()=>{
    source=spawn(process.execPath,[resolve(workspace,'scripts/dev-workshops.mjs'),id],{cwd:workspace,env,stdio:['ignore','pipe','pipe']});source.stdout.on('data',b=>output+=b);source.stderr.on('data',b=>output+=b);
    await expect.poll(async()=>{if(source.exitCode!==null)throw Error('Source exited '+source.exitCode+' '+output);try{return(await fetch('http://127.0.0.1:'+sourcePort+'/core/')).status}catch{return 0}},{timeout:120000}).toBe(200);
    track(page);await page.goto('http://127.0.0.1:'+sourcePort+'/core/');await page.getByRole('button',{name:'项目',exact:true}).click();await page.waitForURL('**/apps/'+id);const projects=await inspect(page);report.sourceProjectListSHA256=sha(JSON.stringify(projects));report.sourceProjectCount=(projects.items||projects).length;expect(report.sourceProjectCount).toBe(id==='galgame-workshop'?1:3);await expect(page.getByText((projects.items||projects)[0].title,{exact:true}).first()).toBeVisible();await info.attach('source-library-projects',{body:await page.screenshot({fullPage:true}),contentType:'image/png'});await page.goto('about:blank');report.checks.push('source original independent account and exact existing project count');
   });
   await test.step('Normal App takes over the same root through the public lifecycle lease',async()=>{
    app=await _electron.launch({executablePath:createRequire(resolve(repo,'desktop/package.json'))('electron'),args:[resolve(repo,'desktop')],cwd:repo,env,timeout:120000});app.process().stdout?.on('data',b=>output+=b);app.process().stderr?.on('data',b=>output+=b);const p=await app.firstWindow({timeout:240000});track(p);await p.waitForURL('**/core/',{timeout:120000});expect(await app.evaluate(({app})=>app.getPath('userData'))).toBe(root);await p.getByRole('button',{name:'项目',exact:true}).click();await p.waitForURL('**/apps/'+id);const projects=await inspect(p);expect(sha(JSON.stringify(projects))).toBe(report.sourceProjectListSHA256);await expect(p.getByText((projects.items||projects)[0].title,{exact:true}).first()).toBeVisible();await info.attach('normal-app-library-projects',{body:await p.screenshot({fullPage:true}),contentType:'image/png'});report.checks.push('normal App public lease takeover, same Library root/account/projects');
    const exited=app.waitForEvent('close');await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].close());await exited;closed=true;report.checks.push('normal App graceful close after idle/save checks');const cli=JSON.parse((await run(process.execPath,[resolve(repo,'scripts/local-source.mjs'),'status'],{cwd:repo})).stdout);expect(cli.root).toBe(root);expect(cli.running).toBe(false);
   });
   expect(report.errors).toEqual([]);expect(report.modelsCalled).toBe(0);
  }finally{
   if(app&&!closed)await app.close().catch(()=>{});
   await run(process.execPath,[resolve(workspace,'scripts/dev-workshops.mjs'),'stop'],{cwd:workspace,env,timeout:30000}).catch(()=>{});
   report.output=output;await info.attach('legacy-library-adoption-report',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});
  }
 });
}
