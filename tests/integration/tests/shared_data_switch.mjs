/** Real packaged desktop -> hot source -> packaged desktop, using disposable data. */
import {createRequire} from 'node:module';
import {resolve} from 'node:path';
import {mkdtemp, mkdir, open, writeFile} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import assert from 'node:assert/strict';
const root=resolve(import.meta.dirname,'..');
const require=createRequire(resolve(root,'repos/thought-workshop/web/package.json'));
const {_electron, chromium}=require('@playwright/test');
const output=resolve(root,'.local/shared-data-switch');await mkdir(output,{recursive:true});
const run=await mkdtemp(resolve(output,'run-'));
const env={...process.env,FPL_DESKTOP_STATE_ROOT:resolve(run,'state'),FPL_HOT_DEV_CONTROL_ROOT:resolve(run,'control'),PYTHONPATH:''};
delete env.ELECTRON_RUN_AS_NODE;
const executablePath=resolve(root,'repos/thought-workshop/.runtime/desktop/0.2.1/思绪工坊.app/Contents/MacOS/Electron');
const launch=()=>_electron.launch({executablePath,env,timeout:60000});
const ready=async app=>{const page=await app.firstWindow({timeout:60000});await page.waitForURL('**/core/');await page.getByRole('heading',{name:'思绪工坊',exact:true}).waitFor({timeout:60000});return page;};
const create=async(page,title)=>page.evaluate(async title=>{
 const csrf=document.cookie.split('; ').find(x=>x.startsWith('dsh_thought_workshop_csrf='))?.split('=').slice(1).join('=');
 const r=await fetch('/v1/thought-workshop/knowledge-bases',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':decodeURIComponent(csrf)},body:JSON.stringify({title,description:''})});
 if(!r.ok)throw Error(await r.text());return (await r.json()).id;
},title);
const list=page=>page.evaluate(async()=>{const r=await fetch('/v1/thought-workshop/knowledge-bases');if(!r.ok)throw Error(String(r.status));return await r.text();});
let formal,dev,browser;
const log=await open(resolve(run,'hot-dev.log'),'a',0o600);
try {
 formal=await launch();let page=await ready(formal);
 const first=await create(page,'Shared state from packaged desktop');
 dev=spawn(process.execPath,[resolve(root,'scripts/dev-workshops.mjs'),'thought-workshop','--desktop'],{cwd:root,env,stdio:['ignore',log.fd,log.fd]});
 for(let i=0;i<300;i++){
  if(dev.exitCode!==null)throw Error('Hot source exited; inspect '+run);
  try{if((await fetch('http://127.0.0.1:19763/ready')).ok)break;}catch{}
  if(i===299)throw Error('Hot source readiness timed out');
  await new Promise(r=>setTimeout(r,200));
 }
 browser=await chromium.launch({channel:'chrome',headless:true});page=await browser.newPage();
 await page.goto('http://127.0.0.1:19763/core/');
 await page.getByRole('heading',{name:'思绪工坊',exact:true}).waitFor({timeout:60000});
 assert((await list(page)).includes(first));
 const second=await create(page,'Shared state from source');
 await browser.close();browser=undefined;
 formal=await launch();page=await ready(formal);
 const data=await list(page);assert(data.includes(first)&&data.includes(second));
 await page.screenshot({path:resolve(run,'shared-home.png')});
 await formal.close();formal=undefined;
 dev.kill('SIGTERM');
 await new Promise(r=>dev.once('exit',r));dev=undefined;
 await writeFile(resolve(run,'result.json'),JSON.stringify({passed:true,roundTrip:true,projects:2,sourceRoot:env.FPL_DESKTOP_STATE_ROOT},null,2));
 console.log(JSON.stringify({passed:true,roundTrip:true,projects:2,report:run}));
} finally {
 await browser?.close();await formal?.close();
 if(dev?.exitCode===null)dev.kill('SIGTERM');
 await log.close();
}
