import test from 'node:test';
import assert from 'node:assert/strict';
import {Context} from '@deepseek-ai/cordis';
import {mkdtemp,rm,readFile,writeFile,mkdir} from 'node:fs/promises';
import {tmpdir,homedir} from 'node:os';
import {join,resolve} from 'node:path';
import {createHash} from 'node:crypto';
import {DshCore} from '../lib/index.js';
async function fixture(t){const root=await mkdtemp(join(tmpdir(),'fpl-embedded-dsh-')),ctx=new Context();ctx.provide('typert',{register:()=>()=>{}});let service;const fiber=ctx.plugin({inject:['typert'],apply(scope){service=new DshCore(scope,{runtimeRoot:root})}});await fiber;t.after(async()=>{await fiber.dispose();await rm(root,{recursive:true,force:true})});return {service,root,ctx};}
test('DSH adapter works without Core endpoint, credentials or process registration',async t=>{const {service}=await fixture(t);const unregister=service.registerApplication({id:'visual-workshop',name:'Visual',dashboard:{url:'http://127.0.0.1:9361/apps/visual-workshop'}});assert.equal(service.runtime.has('core'),false);const state=await service.invoke({method:'state',params:{}});assert.equal(state.value.mode,'embedded-applications');assert.equal(state.value.applications.length,1);assert.equal('endpoint' in state.value,false);assert.throws(()=>service.manageLocalService({id:'core'}),/内嵌/);const stop=await service.invoke({method:'setup.start',params:{id:'core'}});assert.equal(stop.error.code,'retired_core_service');unregister();assert.equal((await service.invoke({method:'state',params:{}})).value.applications.length,0)});
test('old standalone Core configuration is rejected instead of silently reconnecting',async()=>{const ctx=new Context();ctx.provide('typert',{register:()=>()=>{}});assert.throws(()=>new DshCore(ctx,{endpoint:'http://127.0.0.1:19310'}),/已退役/)});
test('application artifacts stream and survive adapter recreation; tampering and aborted streams fail closed',async t=>{const {service,root}=await fixture(t);service.registerApplication({id:'video-editor',name:'Video'});const data=Buffer.alloc(2*1024*1024+27,77),sha=createHash('sha256').update(data).digest('hex');const resource=await service.importResourceStream((async function*(){yield data.subarray(0,19);yield data.subarray(19)})(),{name:'original.mp4',mime_type:'video/mp4',application_id:'video-editor',byte_size:data.length,sha256:sha});const chunks=[];let offset=0;for(;;){const part=await service.resourceChunk(resource.id,offset);chunks.push(Buffer.from(part.data_base64,'base64'));offset=part.next_offset;if(part.eof)break}assert.deepEqual(Buffer.concat(chunks),data);await assert.rejects(service.resource('../escape'),/当前 DSH/);await assert.rejects(service.importResourceStream((async function*(){yield data})(),{name:'bad',mime_type:'video/mp4',application_id:'video-editor',byte_size:data.length,sha256:'0'.repeat(64)}),/摘要/);const path=join(root,'transfers/resources',resource.id,'content');await writeFile(path,Buffer.alloc(data.length,88),{mode:0o600});await assert.rejects(service.resourceChunk(resource.id),/摘要/);const abort=new AbortController();abort.abort();await assert.rejects(service.importResource(data,{name:'aborted',mime_type:'video/mp4',application_id:'video-editor'},abort.signal));await assert.rejects(service.resource('old-core-id'),/当前 DSH/)});

test('unmanaged app reads canonical Library credentials and never resumes stale managed records',async t=>{
 const {service,root}=await fixture(t);const records=join(root,'records');await mkdir(records,{recursive:true});await writeFile(join(records,'dsh-video-editor.json'),'corrupt obsolete record');
 service.manageLocalService({id:'dsh-video-editor',endpoint:'http://127.0.0.1:9362'});
 assert.equal((await service.localServiceConfiguration('dsh-video-editor')).credentialFile,join(homedir(),'Library/Application Support/FPL/dsh-video-editor/plugin.json'));
 assert.equal((await service.invoke({method:'setup.resume',params:{id:'dsh-video-editor'}})).error.code,'application_control_external');
 assert.equal((await service.invoke({method:'setup.status',params:{}})).value[0].mode,'external');
 assert.throws(()=>service.manageLocalService({id:'dsh-thought-workshop',manageService:true}),/明确选择/);
});
