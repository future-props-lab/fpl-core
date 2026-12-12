import {test, expect} from '@playwright/test';
import {startComponentFixture} from './component-fixture';
import {mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
let fixture:Awaited<ReturnType<typeof startComponentFixture>>;
const products=['visual-workshop','video-editor','presentation-workshop','thought-workshop','galgame-workshop','audio-annotation'];
test.beforeAll(async()=>{
 fixture=await startComponentFixture('model-input',`import React from 'react';import{createRoot}from'react-dom/client';import{QueryClient,QueryClientProvider}from'@tanstack/react-query';import{CoreOwnerAccess}from'@platform/auth/AccountAccess';import{configureCorePlatform}from'@platform/embedded';import{ModelTestPage}from'@features/models/conversation/ModelTestPage';import '@shared/ui/theme.css';import '@app/styles.css';import '../../../src/core.css';const application=new URLSearchParams(location.search).get('product')||'core';configureCorePlatform({apiPrefix:'/v1',routePrefix:'',csrfCookie:'csrf',product:{application,name:application,projectsUrl:'/'}});createRoot(document.getElementById('root')).render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><CoreOwnerAccess profile={{id:'isolated',username:'test',display_name:'Test',role:'admin',revision:1,active:true,legacy:false}} permissions={[]}><ModelTestPage/></CoreOwnerAccess></QueryClientProvider>);`);
 await mkdir(resolve(import.meta.dirname,'../../.local/model-input-20261210/screenshots'),{recursive:true});
});
test.afterAll(async()=>{await fixture?.close()});
const declarations=[
 {id:'a',provider_id:'gateway',kind:'video',workflow_capabilities:{parameters:{width:{default:1344,minimum:256,maximum:2048,step:32},height:{default:768,minimum:256,maximum:2048,step:32}},supports_ratio:false,reference_limits:{image:1,audio:3,video:0}}},
 {id:'b',provider_id:'gateway',kind:'video',workflow_capabilities:{parameters:{megapixels:{default:.9,minimum:.1,maximum:2,step:.1},upscale_factor:{default:1.5,minimum:1,maximum:2,step:.1}},supports_ratio:true,reference_limits:{image:9,audio:3,video:1}}},
 {id:'image',provider_id:'gateway',kind:'image',sizes:['1024x1024'],max_reference_images:1,reference_mime_types:['image/png']},
];
async function mock(page:any){
 const posts:any[]=[],uploads=[{id:'i1',name:'first.png',mime_type:'image/png'},{id:'i2',name:'second.png',mime_type:'image/png'},{id:'v1',name:'source.mp4',mime_type:'video/mp4'},{id:'a1',name:'voice.wav',mime_type:'audio/wav'}];let uploaded=0;
 await page.route('**/v1/**',async(route:any)=>{
  const req=route.request(),path=new URL(req.url()).pathname;
  if(path==='/v1/model-providers')return route.fulfill({json:{revision:1,providers:[{id:'gateway',name:'模拟标准网关',kind:'openai',enabled:true,models:[{id:'a',label:'U06 fixture',slug:'U06-9图3音频-V5',capabilities:['video_generation'],enabled:true},{id:'b',label:'U17 fixture',slug:'U17-9图1视频3音频V1-api',capabilities:['video_generation'],enabled:true},{id:'image',label:'Image fixture',slug:'image',capabilities:['image_generation'],enabled:true},{id:'speech',label:'Speech fixture',slug:'speech',capabilities:['speech_synthesis','speech_recognition'],enabled:true}]}],suppliers:[],default_model_ids:{}}});
  if(path==='/v1/rpc')return route.fulfill({json:{models:declarations}});
  if(path==='/v1/resources')return route.fulfill({json:uploads[uploaded++]});
  if(path.endsWith('/content'))return route.fulfill({contentType:'image/png',body:Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jrWQAAAAASUVORK5CYII=','base64')});
  if(path.startsWith('/v1/tasks/'))return route.fulfill({json:{id:'task-'+posts.length,status:'completed',request:posts.at(-1),text:'模拟成功',result:{resources:[]},can_resume:false,error:null}});
  if(path==='/v1/tasks'&&req.method()==='POST'){const body=req.postDataJSON();posts.push(body);return route.fulfill({json:{id:'task-'+posts.length,status:'completed',request:body,text:'模拟成功',result:{resources:[]},can_resume:false,error:null}})}
  return route.fulfill({json:{items:[]}});
 });return posts;
}
async function select(page:any,label:string){await page.getByRole('combobox',{name:'模型',exact:true}).click();await page.getByRole('option',{name:new RegExp(label)}).click()}
for(const product of products)test(`${product} 共用模型页：参数恢复与跨能力素材保留（模拟接口）`,async({page})=>{
 const posts=await mock(page);await page.goto(fixture.url+'?product='+product);
 // Optional workflow defaults belong to the provider. Only explicit inputs
 // should enter model memory and the submitted request.
 await expect(page.getByLabel('宽度',{exact:true})).toHaveValue('');
 await expect(page.getByLabel('高度',{exact:true})).toHaveValue('');
 await page.getByLabel('宽度',{exact:true}).fill('1024');
 await page.getByLabel('时长',{exact:true}).fill('6');
 await page.getByLabel('输入素材',{exact:true}).setInputFiles([{name:'first.png',mimeType:'image/png',buffer:Buffer.from('one')},{name:'second.png',mimeType:'image/png',buffer:Buffer.from('two')},{name:'source.mp4',mimeType:'video/mp4',buffer:Buffer.from('video')},{name:'voice.wav',mimeType:'audio/wav',buffer:Buffer.from('audio')}]);
 await expect(page.getByText('voice.wav',{exact:true})).toBeVisible();
 await page.getByLabel('输入',{exact:true}).fill('模拟分镜');
 await page.getByRole('button',{name:'提交任务',exact:true}).click();await expect(page.getByText(/本次参与 2 个，上限 1/)).toBeVisible();expect(posts).toHaveLength(0);
 await select(page,'U17');await expect(page.getByLabel('百万像素',{exact:true})).toHaveValue('');await expect(page.getByLabel('宽度',{exact:true})).toHaveCount(0);
 await page.getByLabel('百万像素',{exact:true}).fill('0.9');
 await expect(page.getByLabel('本次使用 source.mp4')).toBeChecked();await select(page,'Image fixture');await expect(page.getByLabel('本次使用 voice.wav')).toBeDisabled();await expect(page.getByText('voice.wav',{exact:true})).toBeVisible();
 await select(page,'U06');await expect(page.getByLabel('宽度',{exact:true})).toHaveValue('1024');await expect(page.getByLabel('本次使用 source.mp4')).toBeDisabled();await page.getByLabel('本次使用 second.png').uncheck();
 await page.getByRole('button',{name:'提交任务',exact:true}).click();await expect.poll(()=>posts.length).toBe(1);
 expect(posts[0].resource_ids).toEqual(['i1','a1']);
 expect(posts[0].parameters).toEqual({duration:6,width:1024});
 await expect(page.getByText('模拟成功',{exact:true})).toBeVisible();
 await page.reload();await expect(page.getByLabel('宽度',{exact:true})).toHaveValue('1024');await expect(page.getByLabel('本次使用 second.png')).not.toBeChecked();
 if(product==='visual-workshop')await page.screenshot({path:resolve(import.meta.dirname,'../../.local/model-input-20261210/screenshots/shared-model-input.png'),fullPage:true});
});
test('语音和转录分别记住参数，错误明细不吞掉（模拟接口）',async({page})=>{
 const posts=await mock(page);await page.goto(fixture.url);await select(page,'Speech fixture');
 await page.getByLabel('音色 ID',{exact:true}).fill('configured-voice');await page.getByRole('button',{name:'语音识别',exact:true}).click();await expect(page.getByLabel('音色 ID',{exact:true})).toHaveCount(0);
 await page.getByLabel('语言代码',{exact:true}).fill('ja');await page.getByRole('button',{name:'语音合成',exact:true}).click();await expect(page.getByLabel('音色 ID',{exact:true})).toHaveValue('configured-voice');
 await page.route('**/v1/tasks',route=>route.request().method()==='POST'?route.fulfill({status:422,json:{error:{message:'voice configured-voice is not available',type:'invalid_request_error'}}}):route.fulfill({json:{items:[]}}));
 await page.getByLabel('输入',{exact:true}).fill('测试');await page.getByRole('button',{name:'提交任务',exact:true}).click();await expect(page.getByText(/voice configured-voice is not available/)).toBeVisible();expect(posts).toHaveLength(0);
});
