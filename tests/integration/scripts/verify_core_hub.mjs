/** Real packaged-shell smoke; all state belongs to this isolated run. */
import {createRequire} from 'node:module';
import {resolve,join} from 'node:path';
import {mkdir,readFile,writeFile} from 'node:fs/promises';
import {createServer} from 'node:http';
import {execFileSync} from 'node:child_process';
const root=process.cwd(),require=createRequire(join(root,'repos/fpl-core/web/package.json'));
const {_electron}=require('@playwright/test');
const output=resolve('.local/unified-hub'),state=resolve('repos/fpl-core/.runtime/hub-smoke-state');
await mkdir(output,{recursive:true});
const payload=resolve('repos/thought-workshop/.runtime/service-package');
const source=createServer(async(req,res)=>{
  if(!['/service.json','/service.zip'].includes(req.url)){res.writeHead(404).end();return;}
  try{res.end(await readFile(join(payload,req.url.slice(1))));}catch{res.writeHead(500).end();}
});
await new Promise(r=>source.listen(19400,'127.0.0.1',r));
const appRoot=resolve(process.env.FPL_HUB_APP || 'repos/fpl-core/.runtime/hub-build/0.1.1/Future Props Lab.app');
let electron;
try{
 electron=await _electron.launch({executablePath:join(appRoot,'Contents/MacOS/Electron'),args:[],env:{...process.env,FPL_HUB_STATE_ROOT:state},timeout:60000});
 const page=await electron.firstWindow({timeout:60000});
 await page.getByRole('heading',{name:'你的创作空间'}).waitFor();
 await page.screenshot({path:join(output,'application-center.png')});
 if(!(await page.evaluate(()=>window.fplApplications.status())).installed)await page.getByRole('button',{name:'安装',exact:true}).click();
 await page.getByRole('button',{name:'打开',exact:true}).waitFor({timeout:300000});
 const status=await page.evaluate(()=>window.fplApplications.status());
 if(!status.installed)throw new Error('Missing installation record');
 const coreReady=electron.waitForEvent('window');
 await page.getByRole('button',{name:'模型与公共设置'}).click();
 const core=await coreReady;
 await core.waitForURL('http://127.0.0.1:19310/**');
 if(!core)throw new Error('Missing Core window');
 await core.waitForLoadState('networkidle');
 await page.getByRole('button',{name:'连接账号',exact:true}).click();
 await core.waitForURL('**/setup/authorize?request_id=*');
 await core.screenshot({path:join(output,'authorization.png')});
 await core.getByRole('button',{name:'授权当前账号',exact:true}).click();
 await core.getByRole('status').filter({hasText:'已批准'}).waitFor();
 await page.getByRole('button',{name:'已批准，完成连接',exact:true}).click();
 await expect.poll(()=>page.evaluate(async()=>(await window.fplApplications.status()).awaitingApproval),{timeout:30000}).toBe(false);
 const thoughtReady=electron.waitForEvent('window');
 await page.getByRole('button',{name:'打开',exact:true}).click();
 const thought=await thoughtReady;
 await thought.waitForURL('**/apps/thought-workshop');
 await thought.waitForLoadState('networkidle');
 await thought.getByRole('button',{name:'使用 Core 账号登录',exact:true}).waitFor({timeout:15000}).catch(()=>{});
 if(await thought.getByRole('button',{name:'使用 Core 账号登录',exact:true}).count()){await thought.getByRole('button',{name:'使用 Core 账号登录',exact:true}).click();await thought.waitForURL('**/apps/thought-workshop');await thought.waitForLoadState('networkidle');}
 await expect.poll(()=>thought.evaluate(async()=>{try{return (await fetch('/v1/auth/me').then(r=>r.json())).user!=null;}catch{return false;}}),{timeout:30000}).toBe(true);
 const identity=await thought.evaluate(()=>fetch('/v1/auth/me').then(r=>r.json()));
 if(!identity.user)throw new Error('工坊统一身份登录失败');
 await thought.screenshot({path:join(output,'thought.png')});
 await writeFile(join(output,'result.json'),JSON.stringify({installed:true,status,authorizationCompleted:true,thoughtAuthenticated:true},null,2));
}catch(e){
 await writeFile(join(output,'failure.txt'),String(e));
 for(const p of await electron?.windows()||[]){await p.screenshot({path:join(output,'failure-'+Date.now()+'.png')}).catch(()=>{});await writeFile(join(output,'failure-body.txt'),await p.locator('body').innerText().catch(()=>''));}
 throw e;
}finally{
 try{const installed=JSON.parse(await readFile(join(state,'runtime/records/dsh-thought-workshop.json'),'utf8'));execFileSync(process.execPath,[join(installed.directory,'scripts/application.mjs'),'stop','--state-root',join(state,'data/workshops/dsh-thought-workshop'),'--port','19363'],{env:{...process.env,DSH_FPL_LOCK_PYTHON:installed.python},stdio:'pipe'});}catch{}
 await electron?.close().catch(()=>{});
 const python=join(appRoot,'Contents/Resources/python/bin/python3');
 try{execFileSync(python,['-m','dsh_core_worker.cli','stop','--root',join(state,'data/core'),'--port','19310'],{env:{...process.env,PYTHONPATH:''},stdio:'pipe'});}catch{}
 await new Promise(r=>source.close(r));
}
