/** Compose provider-owned Go source entrypoints without opening business stores. */
import {readFile,mkdir,open} from 'node:fs/promises';
import {execFile,spawn} from 'node:child_process';
import {promisify} from 'node:util';
import {resolve} from 'node:path';
import {stopService} from './close-window.mjs';
import {developmentDesktopExecutable} from './development-app.mjs';
const execute=promisify(execFile);
/** Never remove the backend while the window is saving through it. */
export async function closeNativeSource({closeDesktop,stopBackend,resumeBackend}){
 await closeDesktop();
 try{await stopBackend()}catch(error){await resumeBackend().catch(()=>{});throw error}
}
export async function requestDesktopClose(desktop,timeout=300000,{discard=false}={}){
 if(!desktop||desktop.exitCode!==null||desktop.signalCode!==null)return;
 await new Promise((resolve,reject)=>{
  const cleanup=()=>{clearTimeout(timer);desktop.off('exit',done);desktop.off('error',failed);desktop.off('message',message)};
  const done=()=>{cleanup();resolve()};
  const message=value=>{if(value?.type==='fpl:close-cancelled')failed(Error('已返回编辑，开发服务继续保留'))};
  const failed=error=>{cleanup();reject(error)};
  const timer=setTimeout(()=>{cleanup();reject(Error('桌面窗口尚未确认保存关闭，开发服务继续保留'))},timeout);
  desktop.once('exit',done);desktop.once('error',failed);desktop.on('message',message);
  try{desktop.send({type:'fpl:close',discard},error=>{if(error)failed(error)})}catch(error){failed(error)}
 });
}
export async function startNativeSource({root,product,options}){
 const runtime=resolve(root,'.runtime/local-source.json');
 let closed=false,working=false,backendRunning=false,desktop;
 const cli=async action=>JSON.parse((await execute(process.execPath,[resolve(root,'scripts/local-source.mjs'),action],{cwd:root,timeout:240000,maxBuffer:1<<20})).stdout);
 const q=JSON.parse(await readFile(runtime,'utf8'));
 if(q.version!==2||q.mode!=='embedded'||q.application!=='dsh-'+product.id)throw Error('需要已经迁入的本应用 Go 账号，未初始化替代数据');
 const url=`http://127.0.0.1:${q.application_port}/__desktop/entry`;
 async function start(next){
  working=true;
  try{
   const result=await cli('start');if(!result.ready)throw Error('本应用尚未就绪');backendRunning=true;closed=false;
   if(next.desktop&&(!desktop||desktop.exitCode!==null||desktop.signalCode!==null)){
    const directory=resolve(root,'.runtime/source-development');await mkdir(directory,{recursive:true,mode:0o700});const log=await open(resolve(directory,'desktop.log'),'a',0o600);
    const env={...process.env,...q.environment,FPL_HOT_DEV_MANAGED:'1',FPL_APPLICATION_LOCAL_URL:url,FPL_APPLICATION_LOCAL_STATE:resolve(q.application_root,'desktop'),FPL_APPLICATION_RUNTIME:runtime};delete env.ELECTRON_RUN_AS_NODE;
    desktop=spawn(await developmentDesktopExecutable({root,id:product.id,title:product.title}),[resolve(root,'desktop/local-source.mjs')],{cwd:root,env,stdio:['ignore',log.fd,log.fd,'ipc']});await new Promise((ok,fail)=>{desktop.once('spawn',ok);desktop.once('error',fail)});await log.close();
   }
   if(next.browser)spawn('open',[url],{stdio:'ignore'}).on('error',()=>{});
  }finally{working=false;}
 }
 async function close({discard=false}={}){
  if(closed)return;working=true;
  try{
   await closeNativeSource({
    closeDesktop:()=>requestDesktopClose(desktop,300000,{discard}),
    stopBackend:async()=>{
     await stopService(async(action,...extra)=>JSON.parse((await execute(q.application_binary,[action,'--data-root',q.application_root,...extra],{env:{...process.env,...q.environment},timeout:240000,maxBuffer:1<<20})).stdout),discard);
     backendRunning=false;
    },
    resumeBackend:()=>cli('resume'),
   });
   closed=true;
  }finally{working=false;}
 }
 await start(options);console.log(`${product.title}: ${url} | 数据 ${q.application_root}`);
 return {id:product.id,url,state:q.application_root,close,canClose:async()=>working?'busy':'idle',ensureStarted:start,get closed(){return closed},get backendRunning(){return backendRunning},get desktopRunning(){return Boolean(desktop&&desktop.exitCode===null&&desktop.signalCode===null)}};
}
