/** Compose provider-owned Go source entrypoints without opening business stores. */
import {readFile,mkdir,open} from 'node:fs/promises';
import {execFile,spawn} from 'node:child_process';
import {promisify} from 'node:util';
import {resolve} from 'node:path';
import {developmentDesktopExecutable} from '../../../packages/desktop-runtime/development-app.mjs';
const execute=promisify(execFile);
export async function startNativeSource({root,product,options}){
 const runtime=resolve(root,'.runtime/local-source.json');
 let closed=false,working=false,backendRunning=false,desktop;
 const cli=async action=>JSON.parse((await execute(process.execPath,[resolve(root,'scripts/local-source.mjs'),action],{cwd:root,timeout:240000,maxBuffer:1<<20})).stdout);
 const waitGone=async pid=>{for(let i=0;i<50;i++){await new Promise(resolve=>setTimeout(resolve,100));try{process.kill(pid,0)}catch{return true}}return false};
 // A development controller stop may be refused by an unresolved task/result
 // barrier. Terminate only the backend it started; ledgers stay on disk for the
 // next start to reconcile.
 const forceStop=async()=>{
  let raw;try{raw=await cli('status')}catch{return false}
  const state=raw.application||raw;
  if(!state||!Number.isInteger(state.pid)||state.pid<1)return true;
  try{process.kill(state.pid,'SIGTERM')}catch{return true}
  if(await waitGone(state.pid))return true;
  try{process.kill(state.pid,'SIGKILL')}catch{}
  return await waitGone(state.pid);
 };
 const q=JSON.parse(await readFile(runtime,'utf8'));
 if(q.version!==2||q.mode!=='embedded'||q.application!=='dsh-'+product.id)throw Error('需要已经迁入的本应用 Go 账号，未初始化替代数据');
 const url=`http://127.0.0.1:${q.application_port}/__desktop/entry`;
 async function start(next){
  working=true;
  try{
   const result=await cli('start');if(!result.ready)throw Error('本应用尚未就绪');backendRunning=true;closed=false;
   if(next.desktop&&(!desktop||desktop.exitCode!==null||desktop.signalCode!==null)){
    const directory=resolve(root,'.runtime/source-development');await mkdir(directory,{recursive:true,mode:0o700});const log=await open(resolve(directory,'desktop.log'),'a',0o600);
    const env={...process.env,...q.environment,FPL_APPLICATION_LOCAL_URL:url,FPL_APPLICATION_LOCAL_STATE:resolve(q.application_root,'desktop'),FPL_APPLICATION_RUNTIME:runtime};delete env.ELECTRON_RUN_AS_NODE;
    desktop=spawn(await developmentDesktopExecutable({root,id:product.id,title:product.title}),[resolve(root,'desktop/local-source.mjs')],{cwd:root,env,stdio:['ignore',log.fd,log.fd]});await new Promise((ok,fail)=>{desktop.once('spawn',ok);desktop.once('error',fail)});await log.close();
   }
   if(next.browser)spawn('open',[url],{stdio:'ignore'}).on('error',()=>{});
  }finally{working=false;}
 }
 async function close(){
  if(closed)return;working=true;
  try{
   // The provider first obtains save acknowledgements and settles its task fence.
   // Only after that public stop succeeds may this owned, saved UI shell exit.
   try{await cli('stop')}catch(error){
    await cli('resume').catch(()=>{});
    if(!await forceStop())throw error;
    console.error(`${product.id}: 停止屏障未通过，已强制结束开发后端；任务与回执保留在数据目录待下次核对`);
   }
   backendRunning=false;
   if(desktop&&desktop.exitCode===null&&desktop.signalCode===null)desktop.kill('SIGTERM');
   closed=true;
  }finally{working=false;}
 }
 await start(options);console.log(`${product.title}: ${url} | 数据 ${q.application_root}`);
 return {id:product.id,url,state:q.application_root,close,canClose:async()=>working?'busy':'idle',ensureStarted:start,get closed(){return closed},get backendRunning(){return backendRunning},get desktopRunning(){return Boolean(desktop&&desktop.exitCode===null&&desktop.signalCode===null)}};
}
