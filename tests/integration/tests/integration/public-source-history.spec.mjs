import {createRequire} from 'node:module';
import {readFile} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {resolve} from 'node:path';
import {createHash} from 'node:crypto';
const root=resolve(import.meta.dirname,'../..');
const {test,expect}=createRequire(resolve(root,'repos/video-editor/web/package.json'))('@playwright/test');
const execute=promisify(execFile),sha=b=>createHash('sha256').update(b).digest('hex');
const applications=['video-editor','presentation-workshop','thought-workshop','visual-workshop'];
const selected=process.env.FPL_HISTORY_APPS?.split(',')||applications;
if(selected.some(a=>!applications.includes(a)))throw Error('Unknown history application');
const cell=(row,key)=>row.Values[row.Columns.indexOf(key)]?.Value;
const title=(row,key)=>{const c=row.Values[row.Columns.indexOf(key)];return c?.Kind==='null'?null:c?.Value};
for(const name of selected)test(name+' preserves original public assistant and code-agent history',async({browser},info)=>{
 info.annotations.push({type:'twp',description:'public-source-history.'+name});
 const repo=resolve(root,'repos',name),q=JSON.parse(await readFile(resolve(repo,'.runtime/local-source.json'),'utf8'));
 const dataRoot=q.application_root||q.visual_root,base='http://127.0.0.1:'+(q.application_port||q.visual_port),core=resolve(dataRoot,'core');
 const publication=JSON.parse(await readFile(resolve(core,'published-public-history.json'),'utf8'));
 expect(publication.State).toBe('published_observation_only');
 const plan=JSON.parse(await readFile(resolve(core,'accounts',sha(publication.Account),'amadeus/.public-history-import.json'),'utf8'));
 const old=plan.Projected.filter(x=>x.Table==='amadeus_conversations'),oldIDs=new Set(old.map(r=>cell(r,'id')));
 const report={application:name,accountSHA256:sha(publication.Account),checks:[],conversations:old.length,messages:0,runs:0,events:0,workFiles:0,skillFiles:0,unknownJobs:0,externalRequests:[],modelCalls:0,pageErrors:[]};
 const ctx=await browser.newContext(),page=await ctx.newPage();
 page.on('pageerror',e=>report.pageErrors.push(e.message));page.on('request',r=>{const u=new URL(r.url());if(/^https?:/.test(u.protocol)&&u.origin!==base)report.externalRequests.push(u.origin);if(r.method()==='POST'&&/\/(generation-batches|image-generations|video-generations|audio-generations|model-turn)$/.test(u.pathname))report.modelCalls++});
 const cli=async action=>JSON.parse((await execute(process.execPath,[resolve(repo,'scripts/application.mjs'),action],{cwd:root,timeout:240000})).stdout).application;
 const closeSession=async()=>{if(page.isClosed()||!page.url().startsWith(base))return;await page.evaluate(async app=>{const r=await fetch('/v1/auth/me');if(!r.ok)return;const me=await r.json(),d={scope:JSON.stringify([app,me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:d}));await Promise.all(d.pending)},q.application||'dsh-visual-workshop')};
 let headers={};const get=async path=>{const r=await ctx.request.get(base+path);expect(r.status(),name+' '+path).toBe(200);return r};
 const api=async(path,method='GET',data)=>{const r=await ctx.request.fetch(base+path,{method,headers,...(data===undefined?{}:{data})});expect(r.status(),method+' '+path).toBe(200);return r.json()};
 const enter=async()=>{await page.goto(base+'/__desktop/entry');await page.getByRole('button',{name:'本地进入',exact:true}).click();await expect.poll(async()=> (await ctx.request.get(base+'/v1/auth/me')).status()).toBe(200);const cookies=await ctx.cookies(base),csrf=cookies.find(c=>c.name.endsWith('_csrf')&&c.name!=='core_csrf');expect(csrf).toBeTruthy();headers={Origin:base,'X-CSRF-Token':csrf.value};expect((await api('/v1/auth/me')).user.id).toBe(publication.Account)};
 try{
  await enter();const summary=await api('/v1/amadeus/source-history');expect(summary).toEqual(publication.Assistant);
  report.unknownJobs=summary.UnknownJobs;expect(summary.UnknownJobs).toBe(plan.Projected.filter(r=>r.Table==='amadeus_native_jobs'&&cell(r,'status')==='unknown').length);
  await test.step('Read every original conversation, message, run, event and complete attachment through public app APIs',async()=>{
   const list=(await api('/v1/amadeus/conversations')).items;for(const row of old){const id=cell(row,'id'),item=list.find(x=>x.id===id);expect(item).toBeTruthy();expect(item.observation_only).toBe(true);expect(item.executor_kind).toBe(cell(row,'executor_kind'));expect(item.agent_id).toBe(title(row,'agent_id'));
    const detail=await api('/v1/amadeus/conversations/'+id),messages=plan.Projected.filter(r=>r.Table==='amadeus_messages'&&cell(r,'conversation_id')===id);expect(detail.messages.length).toBe(messages.length);for(const message of messages){const actual=detail.messages.find(x=>x.id===cell(message,'id'));expect(actual.content).toBe(cell(message,'content'));expect(actual.role).toBe(cell(message,'role'));}report.messages+=messages.length;
    const history=await api('/v1/amadeus/conversations/'+id+'/runs'),items=Array.isArray(history)?history:history.items;const runs=plan.Projected.filter(r=>r.Table==='amadeus_runs'&&cell(r,'conversation_id')===id);expect(items.length).toBe(runs.length);
    for(const run of runs){const actual=items.find(x=>x.run.id===cell(run,'id'));expect(actual.run.status).toBe(cell(run,'status'));const events=plan.Projected.filter(r=>r.Table==='amadeus_run_events'&&cell(r,'run_id')===cell(run,'id'));expect(actual.events.length).toBe(events.length);report.events+=events.length;}report.runs+=runs.length;
    for(const workspace of plan.Workspaces.filter(w=>w.Conversation===id))for(const f of workspace.Files){const segments=f.Path.split('/');let path;if(segments[0]==='skills'){path='/v1/amadeus/conversations/'+id+'/skills/'+encodeURIComponent(segments[1])+'/'+encodeURIComponent(segments[2])+'/files/'+segments.slice(3).map(encodeURIComponent).join('/');report.skillFiles++;}else{path='/v1/amadeus/conversations/'+id+'/files/'+segments.map(encodeURIComponent).join('/');report.workFiles++;}const response=await get(path);const bytes=segments[0]==='skills'?Buffer.from((await response.json()).content):await response.body();expect(bytes.length).toBe(f.Bytes);expect(sha(bytes)).toBe(f.SHA256);}
    await page.goto(base+'/amadeus?conversation='+encodeURIComponent(id));await expect(page.locator('.amadeus-window')).toBeVisible();await expect(page.getByText('迁入历史仅供核对，原任务状态与结果未知记录继续保留。', {exact:false})).toBeVisible();await expect(page.getByRole('textbox',{name:'向 Amadeus 提问',exact:true})).toHaveCount(0);await expect(page.getByRole('button',{name:/^(继续对话|批准并执行|执行已批准操作|执行计划)$/})).toHaveCount(0);
    if(messages.some(r=>cell(r,'content')))await expect(page.locator('.amadeus-message').first()).toBeVisible();
    if((await api('/v1/amadeus/conversations/'+id+'/files')).items.length){await page.getByRole('button',{name:'会话文件',exact:true}).click();await expect(page.getByRole('dialog',{name:'会话文件',exact:true})).toBeVisible();await info.attach(name+'-files',{body:await page.screenshot(),contentType:'image/png'});const image=(await api('/v1/amadeus/conversations/'+id+'/files')).items.find(f=>/\.(png|jpe?g|webp)$/i.test(f.name));if(image){const row=page.getByRole('dialog',{name:'会话文件',exact:true}).locator('.amadeus-file-row').filter({hasText:image.name});await row.getByRole('button',{name:'预览',exact:true}).click();const region=page.getByRole('region',{name:image.name,exact:true});await expect(region.locator('img')).toBeVisible();await expect.poll(()=>region.locator('img').evaluate(i=>i.complete&&i.naturalWidth>0)).toBe(true);const url=await region.locator('img').getAttribute('src');expect(url.startsWith('blob:')).toBe(true);await info.attach(name+'-original-image-decoded',{body:await page.screenshot(),contentType:'image/png'});await page.getByRole('button',{name:'关闭文件预览',exact:true}).click();await expect.poll(()=>page.evaluate(async url=>{try{await fetch(url);return false}catch{return true}},url)).toBe(true);}else await page.getByRole('button',{name:'收起会话文件',exact:true}).click();}
    await info.attach(name+'-history',{body:await page.screenshot(),contentType:'image/png'});
    const before=sha(JSON.stringify(detail));for(const [method,suffix,data] of [['POST','/messages',{expected_revision:detail.conversation.revision,role:'user',content:'must not write'}],['POST','/runs',{agent_id:'codex',agent_model:'synthetic',model_id:'model',mode:'agent'}],['PUT','/files/imports/must-not-write.txt',{content:'must not write'}]]){const r=await ctx.request.fetch(base+'/v1/amadeus/conversations/'+id+suffix,{method,headers,data});expect(r.status()).toBe(409);expect((await r.json()).code).toBe('historical_readonly');}expect(sha(JSON.stringify(await api('/v1/amadeus/conversations/'+id)))).toBe(before);
   }
   report.checks.push('original executor types, complete messages/runs/events and all nine files verified; old write/start refused');
  });
  await test.step('Verify current configuration and unknown task evidence remain, without executing models',async()=>{
   const agents=await api('/v1/code-agents');expect(agents).toBeTruthy();const skills=await api('/v1/core/integrations/skills');expect(skills.items.length).toBe(43);
   if(name==='thought-workshop')expect(await api('/v1/thought-workshop/source-recovery')).toEqual({pending_uploads:6,preserved_unknown:6,replayed:false});
   expect(await api('/v1/amadeus/source-history')).toEqual(summary);report.checks.push('43 Skills and unknown task counts remain, source agent profiles not activated');
  });
  if(name!=='visual-workshop')await test.step('Create independent current conversation and file, then normal same-root application restart',async()=>{
   const id=cell(old[0],'id');await page.goto(base+'/amadeus?conversation='+id);const created=page.waitForResponse(r=>new URL(r.url()).pathname==='/v1/amadeus/conversations'&&r.request().method()==='POST');await page.getByRole('button',{name:'带入历史，新建对话',exact:true}).click();const current=await(await created).json();expect(oldIDs.has(current.id)).toBe(false);await expect(page.getByRole('textbox',{name:'向 Amadeus 提问',exact:true})).toContainText('历史参考');
   let detail=await api('/v1/amadeus/conversations/'+current.id);const message='历史迁入验收：独立保存的新对话，不执行模型。';await api('/v1/amadeus/conversations/'+current.id+'/messages','POST',{expected_revision:detail.conversation.revision,role:'user',content:message,references:[]});const file=Buffer.from('历史迁入后的独立新附件\n');await api('/v1/amadeus/conversations/'+current.id+'/files/imports/history-check.txt','PUT',{content:file.toString()});
   await closeSession();await page.goto('about:blank');await cli('stop');await cli('start');await enter();expect((await api('/v1/amadeus/conversations/'+current.id)).messages.some(x=>x.content===message)).toBe(true);expect(sha(await(await get('/v1/amadeus/conversations/'+current.id+'/files/imports/history-check.txt')).body())).toBe(sha(file));expect(await api('/v1/amadeus/source-history')).toEqual(summary);report.checks.push('independent new message/file survive normal application-only restart; original sealed history still verifies');
  });
  expect(report.modelCalls).toBe(0);expect(report.externalRequests).toEqual([]);expect(report.pageErrors).toEqual([]);
 }finally{await closeSession().catch(()=>{});await page.goto('about:blank').catch(()=>{});await ctx.close();await info.attach('public-history-result',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});}
});
