/** Real source desktop -> business backup -> packaged hub -> uninstall -> reinstall. */
import {createRequire} from 'node:module';
import {resolve,join} from 'node:path';
import {mkdir,readFile,writeFile} from 'node:fs/promises';
import {createServer} from 'node:http';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {pathToFileURL} from 'node:url';
const root=process.cwd(),require=createRequire(join(root,'repos/thought-workshop/web/package.json'));
const {_electron,expect}=require('@playwright/test');
const run=process.env.FPL_HUB_RUN||String(Date.now()),output=resolve('.local/unified-hub-lifecycle',run),state=resolve('repos/fpl-core/.runtime/hub-lifecycle-tests',run);
await mkdir(output,{recursive:true});
const steps=[],record=async(name,detail)=>{steps.push({name,detail});await writeFile(join(output,'steps.json'),JSON.stringify(steps,null,2));};
const hubVersion=JSON.parse(await readFile(resolve('repos/fpl-core/desktop/package.json'),'utf8')).version;
const appRoot=resolve(process.env.FPL_HUB_APP||'repos/fpl-core/.runtime/hub-build/'+hubVersion+'/Future Props Lab.app');
const fixtureText='Preserved attachment for unified FPL lifecycle test.';
const sha=bytes=>createHash('sha256').update(bytes).digest('hex');
const source=createServer(async(req,res)=>{
 if(!['/service.json','/service.zip'].includes(req.url)){res.writeHead(404).end();return;}
 try{res.end(await readFile(resolve('repos/thought-workshop/.runtime/service-package',req.url.slice(1))));}catch{res.writeHead(500).end();}
});
await new Promise((r,j)=>{source.once('error',j);source.listen(19400,'127.0.0.1',r);});
async function api(page,path,body,method=body?'POST':'GET'){
 return page.evaluate(async({path,body,method})=>{
  const csrf=document.cookie.split(';').map(x=>x.trim()).find(x=>x.startsWith('dsh_thought_workshop_csrf='))?.split('=').slice(1).join('=');
  const response=await fetch(path,{method,headers:{'Content-Type':'application/json','X-CSRF-Token':decodeURIComponent(csrf||'')},...(body?{body:JSON.stringify(body)}:{})});
  const data=await response.json();if(!response.ok)throw new Error(JSON.stringify(data));return data;
 },{path,body,method});
}
async function loggedIn(page){
 await page.waitForURL('http://127.0.0.1:19363/**');
 await page.getByRole('button',{name:'使用 Core 账号登录',exact:true}).waitFor({timeout:8000}).catch(()=>{});
 if(await page.getByRole('button',{name:'使用 Core 账号登录',exact:true}).isVisible())await page.getByRole('button',{name:'使用 Core 账号登录',exact:true}).click();
 await expect.poll(()=>page.evaluate(async()=>{try{return !!(await fetch('/v1/auth/me').then(r=>r.json())).user;}catch{return false;}}),{timeout:30000}).toBe(true);
}
let desktop,hub,center,thought,backupPath;
const networkErrors=[];
try{
 const sourceShell=join(state,'source-shell');await mkdir(sourceShell,{recursive:true});
 await writeFile(join(sourceShell,'package.json'),JSON.stringify({name:'isolated-thought-source',type:'module',main:'main.mjs'}));
 await writeFile(join(sourceShell,'main.mjs'),`import {runDesktop} from ${JSON.stringify(pathToFileURL(resolve('repos/fpl-core/packages/desktop-runtime/index.mjs')).href)};
 void runDesktop(${JSON.stringify({title:'思绪工坊迁入来源测试',applicationId:'dsh-thought-workshop',port:19463,path:'/core/',python:resolve('repos/thought-workshop/.runtime/venv/bin/python'),cwd:resolve('thought-workshop'),args:['-m','fpl_thought.cli','desktop'],env:{PYTHONPATH:resolve('repos/thought-workshop/python')+':'+resolve('repos/fpl-core/python')}})});`);
 desktop=await _electron.launch({executablePath:createRequire(resolve('repos/thought-workshop/desktop/package.json'))('electron'),args:[sourceShell],env:{...process.env,FPL_DESKTOP_STATE_ROOT:join(state,'source')},timeout:60000});
 const old=await desktop.firstWindow({timeout:60000});await old.waitForURL('**/core/');
 await expect.poll(()=>old.evaluate(async()=>!!(await fetch('/v1/auth/me').then(r=>r.json())).user),{timeout:30000}).toBe(true);
 const kb=await api(old,'/v1/thought-workshop/knowledge-bases',{title:'Desktop migration fixture',description:'Isolated source'});
 const attachment=await old.evaluate(async(text)=>{
  const csrf=decodeURIComponent(document.cookie.split(';').map(x=>x.trim()).find(x=>x.startsWith('dsh_thought_workshop_csrf='))?.split('=').slice(1).join('=')||'');
  const form=new FormData();form.set('upload',new File([text],'kept.txt',{type:'text/plain'}));
  const r=await fetch('/v1/thought-workshop/attachments',{method:'POST',headers:{'X-CSRF-Token':csrf,'Idempotency-Key':crypto.randomUUID()},body:form});
  const value=await r.json();if(!r.ok)throw new Error(JSON.stringify(value));return value;
 },fixtureText);
 const current=await api(old,'/v1/thought-workshop/knowledge-bases/'+kb.id);
 const note=await api(old,'/v1/thought-workshop/notes',{title:'Migrated note',knowledge_base_id:kb.id,expected_knowledge_revision:current.revision,tags:['kept'],favorite:true,document:{type:'doc',content:[{type:'paragraph',content:[{type:'text',text:'Source desktop text'}]},{type:'attachment',attrs:{assetId:attachment.asset_id,filename:'kept.txt',mimeType:'text/plain',byteSize:Buffer.byteLength(fixtureText)}}]}});
 const noteBody=Object.fromEntries(['title','kind','knowledge_base_id','parent_id','schema_version','document','tags','pinned','favorite'].map(k=>[k,note[k]]));
 await api(old,'/v1/thought-workshop/notes/'+note.id,{...noteBody,title:'Migrated note with history',expected_revision:note.revision},'PUT');
 await api(old,'/v1/thought-workshop/templates',{name:'Migrated template',document:note.document,tags:['kept']});
 const latestKB=await api(old,'/v1/thought-workshop/knowledge-bases/'+kb.id);
 const second=await api(old,'/v1/thought-workshop/notes',{title:'Second migrated note',knowledge_base_id:kb.id,expected_knowledge_revision:latestKB.revision,document:{type:'doc',content:[{type:'paragraph',content:[{type:'text',text:'Second source document'}]}]}});
 const beforeTable=await api(old,'/v1/thought-workshop/knowledge-bases/'+kb.id);
 const tableNote=await api(old,'/v1/thought-workshop/notes',{kind:'multitable',title:'Migrated table',knowledge_base_id:kb.id,expected_knowledge_revision:beforeTable.revision});
 const structure=await api(old,'/v1/thought-workshop/notes/'+tableNote.id+'/multitable');
 await api(old,'/v1/thought-workshop/notes/'+tableNote.id+'/multitable/operations',{expected_revision:structure.revision,operations:[{op:'table.put',table:{id:'fixture_table',name:'Fixture table',position:structure.tables.length,fields:[{id:'fixture_field',name:'Text',type:'text',position:0}],views:[{id:'fixture_view',name:'Grid',type:'grid',position:0}]}},{op:'records.put',table_id:'fixture_table',records:[{id:'fixture_row',position:0,values:{fixture_field:'Kept table cell'}}]}]});
 const backup=await old.evaluate(async()=>{const r=await fetch('/v1/thought-workshop/backup');if(!r.ok)throw new Error(await r.text());return Array.from(new Uint8Array(await r.arrayBuffer()));});
 backupPath=join(output,'desktop-business-backup.zip');await writeFile(backupPath,Buffer.from(backup));
 await record('source-backup',{knowledge:kb.title,note:note.title,attachment_sha256:sha(fixtureText),backup_sha256:sha(Buffer.from(backup))});
 await desktop.close();desktop=undefined;
 hub=await _electron.launch({executablePath:join(appRoot,'Contents/MacOS/Electron'),args:[],env:{...process.env,FPL_HUB_STATE_ROOT:join(state,'target'),PATH:'/usr/bin:/bin'},timeout:60000});
 hub.on('window',page=>{
   page.on('console',message=>{if(message.type()==='error')networkErrors.push({console:message.text().slice(0,1500)});});
   page.on('pageerror',error=>{networkErrors.push({error:String(error)});});
   page.on('response',async r=>{if(new URL(r.url()).pathname.startsWith('/v1/'))networkErrors.push({path:new URL(r.url()).pathname,status:r.status()});if(r.status()>=400){networkErrors.push({path:new URL(r.url()).pathname,status:r.status(),body:(await r.text().catch(()=>'' )).slice(0,800)});}});
 });
 center=await hub.firstWindow({timeout:60000});await center.getByRole('heading',{name:'你的创作空间'}).waitFor();
 await center.waitForFunction(()=>window.fplApplications!=null);
 await center.getByRole('button',{name:'安装',exact:true}).click();
 await expect.poll(()=>center.evaluate(async()=>{const s=await window.fplApplications.status();return s.installed&&!s.operating;}),{timeout:300000}).toBe(true);
 await record('install',{installed:(await center.evaluate(()=>window.fplApplications.status())).installed});
 const coreReady=hub.waitForEvent('window');await center.getByRole('button',{name:'连接账号',exact:true}).click();const core=await coreReady;
 await core.waitForURL('**/setup/authorize?request_id=*');await core.getByRole('button',{name:'授权当前账号',exact:true}).click();await core.getByRole('status').filter({hasText:'已批准'}).waitFor();
 await center.getByRole('button',{name:'已批准，完成连接',exact:true}).click();await expect.poll(()=>center.evaluate(async()=>(await window.fplApplications.status()).awaitingApproval),{timeout:30000}).toBe(false);
 const thoughtReady=hub.waitForEvent('window');await center.getByRole('button',{name:'迁入桌面业务备份',exact:true}).click();thought=await thoughtReady;await loggedIn(thought);await record('authenticated',{url:thought.url().split('#')[0],identity:await api(thought,'/v1/auth/me')});
 // The application entry retains the migration query across SSO via its callback.
 if(!await thought.getByRole('button',{name:'选择桌面业务备份'}).isVisible())await center.getByRole('button',{name:'迁入桌面业务备份'}).click();
 await thought.getByRole('button',{name:'选择桌面业务备份'}).waitFor();
 await thought.locator('input[type=file][accept=".zip,.md,.markdown"]').setInputFiles(backupPath);
 await expect.poll(async()=>JSON.stringify(await api(thought,'/v1/thought-workshop/knowledge-bases')),{timeout:60000}).toContain('Desktop migration fixture');
 let libraries=await api(thought,'/v1/thought-workshop/knowledge-bases');const imported=libraries.find(x=>x.title===kb.title);
 let notes=await api(thought,'/v1/thought-workshop/notes?knowledge_base_id='+imported.id);const migrated=notes.items.find(x=>x.title==='Migrated note with history');
 if(!migrated)throw new Error('Migrated note missing');
 const content=await api(thought,'/v1/thought-workshop/notes/'+migrated.id);
 const fileId=content.document.content.find(n=>n.type==='attachment').attrs.assetId;
 const attachmentBytes=await thought.evaluate(async id=>Array.from(new Uint8Array(await fetch('/v1/files/'+id+'/content').then(r=>r.arrayBuffer()))),fileId);
 if(sha(Buffer.from(attachmentBytes))!==sha(fixtureText))throw new Error('Migrated attachment digest mismatch');
 // Use the public document entry for editor validation.
 await thought.goto('http://127.0.0.1:19363/apps/thought-workshop/knowledge-bases/'+imported.id+'/documents/'+migrated.id);
 await thought.getByRole('textbox',{name:'笔记标题',exact:true}).waitFor({timeout:30000});
 await thought.screenshot({path:join(output,'migrated-note.png')});
 const templates=await api(thought,'/v1/thought-workshop/templates');if(!JSON.stringify(templates).includes('Migrated template'))throw new Error('Template was not migrated');
 const history=await api(thought,'/v1/thought-workshop/notes/'+migrated.id+'/history');
 if(!history.items?.length)throw new Error('History entries missing');
 const historyContent=await api(thought,'/v1/thought-workshop/notes/'+migrated.id+'/history/'+history.items[0].id);
 if(!JSON.stringify(historyContent).includes('Migrated note'))throw new Error('History content missing');
 const migratedTable=notes.items.find(n=>n.title==='Migrated table');if(!migratedTable)throw new Error('Table note missing');
 const targetStructure=await api(thought,'/v1/thought-workshop/notes/'+migratedTable.id+'/multitable');
 const targetTable=targetStructure.tables.find(t=>t.name==='Fixture table');if(!targetTable)throw new Error('Table structure missing');
 const targetRecords=await api(thought,'/v1/thought-workshop/notes/'+migratedTable.id+'/multitable/tables/'+targetTable.id+'/query',{});
 if(!JSON.stringify(targetRecords).includes('Kept table cell'))throw new Error('Table record missing');
 if(sha(await readFile(backupPath))!==sha(Buffer.from(backup)))throw new Error('Source backup was modified');
 await record('migrate',{note:migrated.id,fileId,sourceBackupUnchanged:true,historyPresent:true,templatePresent:true,tableRecordPresent:true});
 const targetBody=Object.fromEntries(['title','kind','knowledge_base_id','parent_id','schema_version','document','tags','pinned','favorite'].map(k=>[k,content[k]]));
 await api(thought,'/v1/thought-workshop/notes/'+migrated.id,{...targetBody,title:'Target edit survives migration retry',expected_revision:content.revision},'PUT');
 // Re-import through the migration action and prove published replay retains IDs.
 await center.getByRole('button',{name:'迁入桌面业务备份'}).click();await thought.getByRole('button',{name:'选择桌面业务备份'}).waitFor();
 await thought.locator('input[type=file][accept=".zip,.md,.markdown"]').setInputFiles(backupPath);
 await thought.waitForTimeout(1800);
 libraries=await api(thought,'/v1/thought-workshop/knowledge-bases');if(libraries.filter(x=>x.title===kb.title).length!==1)throw new Error('Duplicate migration created content');
 if((await api(thought,'/v1/thought-workshop/notes/'+migrated.id)).title!=='Target edit survives migration retry')throw new Error('Migration retry overwrote target edits');
 await record('migration-replay',{sameKnowledgeId:true,targetEditsPreserved:true});
 // Put an unsaved title into the actual editor, then trigger native uninstall.
 await thought.goto('http://127.0.0.1:19363/apps/thought-workshop/knowledge-bases/'+imported.id+'/documents/'+migrated.id);
 const secondImported=notes.items.find(n=>n.title==='Second migrated note');
 const secondReady=hub.waitForEvent('window');
 await hub.evaluate(({BrowserWindow},url)=>{const win=new BrowserWindow({width:1000,height:800,webPreferences:{partition:'persist:fpl-hub-thought',nodeIntegration:false,contextIsolation:true,sandbox:true}});void win.loadURL(url);},'http://127.0.0.1:19363/apps/thought-workshop/knowledge-bases/'+imported.id+'/documents/'+secondImported.id);
 const secondWindow=await secondReady;const secondTitle=secondWindow.getByRole('textbox',{name:'笔记标题',exact:true});await secondTitle.waitFor();await secondTitle.fill('Second window saved by uninstall');
 const title=thought.getByRole('textbox',{name:'笔记标题',exact:true});await title.waitFor();await title.fill('Saved by uninstall');
 await hub.evaluate(({dialog})=>{dialog.showMessageBox=async()=>({response:0,checkboxChecked:false});});
 await center.getByRole('button',{name:'卸载',exact:true}).click();
 await expect.poll(()=>center.evaluate(async()=>{const s=await window.fplApplications.status();return !s.installed&&!s.operating;}),{timeout:90000}).toBe(true);
 await center.getByText('未安装，业务数据已保留',{exact:true}).waitFor();
 await center.screenshot({path:join(output,'uninstalled-data-retained.png')});await record('uninstall',{programRemoved:true,dataRetained:true});
 await center.getByRole('button',{name:'安装',exact:true}).click();await expect.poll(()=>center.evaluate(async()=>{const s=await window.fplApplications.status();return s.installed&&!s.operating;}),{timeout:300000}).toBe(true);
 const reopened=hub.waitForEvent('window');await center.getByRole('button',{name:'打开',exact:true}).click();thought=await reopened;await loggedIn(thought);
 const restored=await api(thought,'/v1/thought-workshop/notes/'+migrated.id);if(restored.title!=='Saved by uninstall')throw new Error('Auto-saved title missing after reinstall');
 if(restored.document.content.find(n=>n.type==='attachment').attrs.assetId!==fileId)throw new Error('Attachment reference changed after reinstall');
 const secondRestored=await api(thought,'/v1/thought-workshop/notes/'+secondImported.id);if(secondRestored.title!=='Second window saved by uninstall')throw new Error('Second window was not saved');
 const restoredBytes=await thought.evaluate(async id=>Array.from(new Uint8Array(await fetch('/v1/files/'+id+'/content').then(r=>r.arrayBuffer()))),fileId);
 if(sha(Buffer.from(restoredBytes))!==sha(fixtureText))throw new Error('Restored attachment digest mismatch');
 const restoredRecords=await api(thought,'/v1/thought-workshop/notes/'+migratedTable.id+'/multitable/tables/'+targetTable.id+'/query',{});
 if(!JSON.stringify(restoredRecords).includes('Kept table cell'))throw new Error('Table record missing after reinstall');
 if(!JSON.stringify(await api(thought,'/v1/thought-workshop/templates')).includes('Migrated template'))throw new Error('Template missing after reinstall');
 const restoredHistory=await api(thought,'/v1/thought-workshop/notes/'+migrated.id+'/history/'+history.items[0].id);
 if(!JSON.stringify(restoredHistory).includes('Migrated note'))throw new Error('History missing after reinstall');
 await record('reinstall-readback',{sameNoteId:true,autoSavedTitle:restored.title,attachmentReferencePreserved:true,secondWindowSaved:true,tableTemplateHistoryPreserved:true});
 await thought.goto('http://127.0.0.1:19363/apps/thought-workshop/knowledge-bases/'+imported.id+'/documents/'+migrated.id);await thought.getByRole('textbox',{name:'笔记标题',exact:true}).waitFor();await thought.screenshot({path:join(output,'reinstalled-note.png')});
 const manifestBytes=await readFile(join(appRoot,'Contents/Resources/build-manifest.json'));
 await writeFile(join(output,'build-manifest.json'),manifestBytes);
 await writeFile(join(output,'result.json'),JSON.stringify({passed:true,steps,output,candidate:{version:hubVersion,buildManifestSha256:sha(manifestBytes),applicationManifestSha256:sha(await readFile(resolve('repos/thought-workshop/.runtime/service-package/service.json')))}},null,2));
 console.log(JSON.stringify({passed:true,output}));
}catch(error){
 if(thought)await writeFile(join(output,'login-probe.json'),JSON.stringify(await thought.evaluate(async()=>{const r=await fetch('/v1/app/login',{method:'POST'});return {status:r.status,detail:r.ok?'redacted':await r.text()};}).catch(e=>({error:String(e)})),null,2));
 await writeFile(join(output,'network-errors.json'),JSON.stringify(networkErrors,null,2));
 await writeFile(join(output,'failure.txt'),String(error));
 for(const [i,page]of (await hub?.windows()||await desktop?.windows()||[]).entries()){await page.screenshot({path:join(output,'failure-'+i+'.png')}).catch(()=>{});await writeFile(join(output,'failure-'+i+'.txt'),await page.locator('body').innerText().catch(()=>''));}
 throw error;
}finally{
 await desktop?.close().catch(()=>{});
 try{const r=JSON.parse(await readFile(join(state,'target/runtime/records/dsh-thought-workshop.json'),'utf8'));execFileSync(process.execPath,[join(r.directory,'scripts/application.mjs'),'stop','--state-root',join(state,'target/data/workshops/dsh-thought-workshop'),'--port','19363'],{env:{...process.env,DSH_FPL_LOCK_PYTHON:r.python},stdio:'pipe'});}catch{}
 await hub?.close().catch(()=>{});
 try{execFileSync(join(appRoot,'Contents/Resources/python/bin/python3'),['-m','dsh_core_worker.cli','stop','--root',join(state,'target/data/core'),'--port','19310'],{env:{...process.env,PYTHONPATH:''},stdio:'pipe'});}catch{}
 await new Promise(r=>source.close(r));
}
