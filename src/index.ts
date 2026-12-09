/** In-process DSH adapter. Every workshop owns its embedded Core and account. */
import {Context} from '@deepseek-ai/cordis';
import Schema from '@deepseek-ai/schemastery';
import type {} from '@deepseek-ai/dsh-typert-registry';
import {TypertRemoteService} from '@deepseek-ai/dsh-typert-protocol';
import {join} from 'node:path';
import {homedir} from 'node:os';
import {RuntimeManager,type ManagedServiceOptions} from './runtime-manager.js';
import {registerNativeTools,type NativeToolSpec,type WorkshopExecutionContext} from './native-tools.js';
import {dashboardSchema} from './applications.js';
import {ResourceStore} from './resource-store.js';
import {SetupError} from './runtime-files.js';
import {remoteInfo} from './remote.js';
import type {Application,CoreResult,RpcRequest,Resource} from './contracts.js';
export * from './contracts.js';
export {remoteInfo} from './remote.js';
export const name='dsh-core';
export const inject=['typert'];
export interface Config {runtimeRoot?:string}
export const Config:Schema<Config>=Schema.object({runtimeRoot:Schema.string().description('本机 DSH 工坊运行与传输目录')});
declare module '@deepseek-ai/cordis'{interface Context{dshCore:DshCore}}
export class DshCore extends TypertRemoteService {
 readonly runtime:RuntimeManager;
 private readonly resources:ResourceStore;
 private readonly applications=new Map<string,Application>();
 private readonly localServices=new Map<string,ManagedServiceOptions>();
 constructor(ctx:Context,config:Config={}){
  super(ctx,'dshCore');
  if(Object.keys(config).some(k=>k!=='runtimeRoot'))throw new SetupError('retired_core_configuration','独立 Core 连接已退役；请连接各工坊自己的服务');
  this.runtime=new RuntimeManager(config.runtimeRoot);this.resources=new ResourceStore(join(this.runtime.root,'transfers/resources'));
  ctx.effect(()=>()=>this.runtime.dispose());
  ctx.effect(()=>ctx.typert.register({package:remoteInfo.package,face:'host',schemas:[],model:{services:[],events:[],objects:[]},invocations:remoteInfo.descriptors}));
 }
 manageLocalService(options:ManagedServiceOptions){
  if(options.id==='core')throw new SetupError('retired_core_service','Core 仅作为工坊内嵌库运行');
  const selected={...options,manageService:options.manageService===true};
  if(selected.manageService&&!selected.nativeGo&&!selected.serviceDirectory)throw new SetupError('explicit_application_required','启停须明确选择本工坊的运行程序和既有数据；请通过工坊公开入口完成安装');
  const handle=this.runtime.register(selected);this.localServices.set(options.id,selected);return handle;
 }
 async localServiceConfiguration(id:string){
  if(id==='core')throw new SetupError('retired_core_service','独立 Core 已停用');
  if(!/^dsh-[a-z][a-z0-9-]{0,79}$/.test(id))throw new SetupError('service_id','服务标识无效');
  const options=this.localServices.get(id),stateRoot=options?.nativeGo?.dataRoot||options?.stateRoot||join(homedir(),'Library/Application Support/FPL',id);
  return {stateRoot,credentialFile:join(stateRoot,'plugin.json')};
 }
 registerNativeTools(ctx:Context,specs:readonly NativeToolSpec[],request:(operation:{method:string;path:string},args:any,execution:WorkshopExecutionContext)=>Promise<any>){return registerNativeTools(ctx,specs,request)}
 registerApplication(application:Application){
  if(!/^[a-z][a-z0-9-]{0,79}$/.test(application.id)||this.applications.has(application.id))throw new SetupError('application_conflict','应用已登记或标识无效');
  const tools=application.tools||[];if(new Set(tools.map(t=>t.name)).size!==tools.length||tools.some(t=>!/^[-a-zA-Z0-9_]{1,80}$/.test(t.name)))throw new SetupError('tool_conflict','应用工具无效或重复');
  const saved={...application,tools:tools.map(t=>({...t,inputSchema:structuredClone(t.inputSchema)})),...(application.dashboard?{dashboard:dashboardSchema.parse(application.dashboard)}:{})};this.applications.set(application.id,saved);
  return ()=>{if(this.applications.get(application.id)===saved)this.applications.delete(application.id)};
 }
 private registered(id:string){if(!this.applications.has(id))throw new SetupError('application_unregistered','请先登记调用方应用')}
 importResourceStream(source:AsyncIterable<Uint8Array>,metadata:{name:string;mime_type:string;application_id:string;byte_size:number;sha256?:string},signal?:AbortSignal):Promise<Resource>{this.registered(metadata.application_id);return this.resources.import(source,metadata,signal)}
 importResource(data:Uint8Array,metadata:{name:string;mime_type:string;application_id:string},signal?:AbortSignal){return this.importResourceStream((async function*(){yield data})(),{...metadata,byte_size:data.byteLength},signal)}
 putResource(data:{name:string;mime_type:string;application_id:string;data_base64:string}){return this.importResource(Buffer.from(data.data_base64,'base64'),data)}
 resource(id:string){return this.resources.read(id)}
 resourceChunk(id:string,offset=0,signal?:AbortSignal){return this.resources.chunk(id,offset,signal)}
 async invoke(request:RpcRequest):Promise<CoreResult<any>>{
  try{
   if(request.method==='state')return {ok:true,value:{mode:'embedded-applications',connected:true,applications:[...this.applications.values()].map(({id,name,dashboard})=>({id,name,dashboard}))}};
   const id=String(request.params.id||'');if(id==='core')throw new SetupError('retired_core_service','独立 Core 已停用；请在工坊内管理账号、模型和任务');
   if(request.method==='setup.status')return {ok:true,value:[...this.localServices].map(([id,o])=>({id,endpoint:o.endpoint,mode:o.manageService?'managed':'external'}))};
   if(!this.localServices.get(id)?.manageService)throw new SetupError('application_control_external','此连接仅使用已启动应用；请通过工坊自身入口启停');
   switch(request.method){
    case 'setup.start':await this.runtime.start(id);break;
    case 'setup.stop':await this.runtime.stop(id);break;
    case 'setup.resume':await this.runtime.resume(id);break;
    default:throw new SetupError('unsupported_method','请通过对应工坊的公开入口管理安装、账号和业务');
   }
   return this.invoke({method:'setup.status',params:{}});
  }catch(e){return {ok:false,error:{code:e instanceof Error&&'code' in e?String(e.code):'runtime_error',message:e instanceof Error?e.message:'工坊运行操作失败'}}}
 }
}
export function apply(ctx:Context,config:Config={}){new DshCore(ctx,config)}
