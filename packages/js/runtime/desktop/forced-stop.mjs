/** Explicit emergency shutdown, separate from ordinary save/discard consent. */
import {constants} from 'node:fs';
import {open,rename,lstat,realpath,readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {randomUUID,createHash} from 'node:crypto';
import {spawn} from 'node:child_process';
import {readDevelopmentRecord,processAlive,claimDevelopmentRecord} from './development-controller.mjs';
/** Keep repeated terminal Ctrl+C from interrupting force's own status probes.
 * POSIX cancellation reaps this spawn's private query process group. Windows
 * terminates the direct query process only; descendant reaping is not promised.
 */
export function runIsolatedControl(file,args,{cwd,env,timeout=10000}={}){
 return new Promise((resolve,reject)=>{
  const child=spawn(file,args,{cwd,env,detached:true,stdio:['ignore','pipe','pipe']});
  let stdout='',stderr='',settled=false;
  const done=(error,result,terminate=false)=>{
   if(settled)return;
   settled=true;clearTimeout(timer);
   if(terminate&&Number.isInteger(child.pid)&&child.pid>0)try{
    // detached:true makes this the group created by our own query spawn, not
    // a PID from application configuration or a running backend's receipt.
    if(process.platform==='win32')child.kill('SIGKILL');
    else process.kill(-child.pid,'SIGKILL');
   }catch(cleanup){
    if(cleanup.code!=='ESRCH')error=Object.assign(Error(`${error.message}；控制查询进程回收失败：${cleanup.message}`,{cause:cleanup}),{code:cleanup.code});
   }
   if(error)reject(error);else resolve(result);
  };
  const timer=setTimeout(()=>done(Error('强制停止的控制查询超时'),undefined,true),timeout);
  child.on('error',error=>done(error));
  child.stdout.on('data',data=>{if(settled)return;stdout+=data;if(stdout.length>1<<20)done(Error('控制查询响应过大'),undefined,true)});
  child.stderr.on('data',data=>{if(settled)return;stderr+=data;if(stderr.length>1<<20)done(Error('控制查询错误输出过大'),undefined,true)});
  child.on('close',(code,signal)=>code===0?done(null,{stdout,stderr}):done(Object.assign(Error(stderr.trim()||`控制查询退出：${signal||code}`),{code})));
 });
}
const execute=runIsolatedControl;
async function processIdentity(pid){
 try{return (await execute('ps',['-ww','-p',String(pid),'-o','lstart=','-o','comm='])).stdout.trim()}
 catch(error){if(error.code===1)return '';throw error}
}

const same=(a,b)=>['pid','boot_id','service','instance','data_root_sha256','origin'].every(key=>a[key]===b[key]);
function runningState(state){
 if(state?.running===false)return false;
 if(state?.running!==true||state.schema_version!==1||state.runtime!=='go'||!Number.isInteger(state.pid)||state.pid<=1||state.pid===process.pid||
  typeof state.boot_id!=='string'||state.boot_id.length<32||typeof state.instance!=='string'||!state.instance||
  typeof state.service!=='string'||!/^dsh-[a-z0-9-]+$/.test(state.service)||
  !/^[a-f0-9]{64}$/.test(state.data_root_sha256)||!/^http:\/\/127\.0\.0\.1:\d+$/.test(state.origin))
  throw Error('强制停止的应用实例身份未确认，未发送信号');
 return true;
}
/** The injected status must come from the application's authenticated CLI.
 * Never infer ownership from an old PID file or an occupied port. */
export async function forceStopService(service,{record,kill=process.kill.bind(process),sleep=ms=>new Promise(r=>setTimeout(r,ms)),identity=processIdentity,graceMs=3000,killMs=3000}={}){
 const target=await service('status');if(!runningState(target))return target;
 if(typeof record!=='function')throw Error('强制停止必须先记录用户意图');
 const intent=await record(target);
 try{
 const current=await service('status');
 if(!runningState(current)){await intent?.cancel?.();return current}
 if(!same(target,current)){await intent?.cancel?.();throw Error('服务实例已改变，未强制结束新实例')}
 const originalProcess=await identity(target.pid);
 if(!originalProcess){await intent?.cancel?.();throw Error('应用进程身份未确认，未发送信号')}
 const sameProcess=async()=>await identity(target.pid)===originalProcess;
 const signal=value=>{try{kill(target.pid,value)}catch(error){if(error.code!=='ESRCH')throw error}};
 const observe=async duration=>{
  const deadline=Date.now()+duration;let lastError;
  do{
   try{
    const state=await service('status');
    if(!runningState(state))return state;
    if(!same(target,state))throw Object.assign(Error('服务实例已改变，未继续强制结束'),{changed:true});
    lastError=undefined;
   }catch(error){if(error.changed)throw error;lastError=error}
   if(Date.now()>=deadline){if(lastError)throw lastError;return null}
   await sleep(Math.min(50,Math.max(1,deadline-Date.now())));
  }while(true);
 };
 signal('SIGTERM');
 let stopped,endpointLost=false;
 try{stopped=await observe(graceMs)}catch(error){
  if(error.changed||!await sameProcess())throw error;
  // A known process can close its control socket before its cleanup hangs.
  // Its captured OS start identity still proves who received the first signal.
  endpointLost=true;
 }
 if(stopped)return stopped;
 // Authenticate once more before escalation; a timeout never grants authority
 // to kill an unrelated or replacement process.
 if(!endpointLost){
  let verified;
  try{verified=await service('status')}catch(error){if(!await sameProcess())throw error}
  if(verified){
   if(!runningState(verified))return verified;
   if(!same(target,verified))throw Error('服务实例已改变，未继续强制结束');
  }
 }
 if(!await sameProcess())throw Error('应用进程身份已变化，未继续强制结束');
 signal('SIGKILL');stopped=await observe(killMs);
 if(!stopped)throw Error('强制停止结果未确认，请查询应用状态');
 return stopped;
 }finally{await intent?.release?.()}
}

export async function recordForcedStop(root,state){
 const canonical=await realpath(root),path=resolve(canonical,'go-force-stop.json');
 const rootInfo=await lstat(canonical);if(!rootInfo.isDirectory()||(rootInfo.mode&0o077))throw Error('强制停止的数据目录必须仅当前用户可访问');
 if(createHash('sha256').update(canonical).digest('hex')!==state.data_root_sha256)throw Error('强制停止记录的数据目录不匹配');
 const lease=await claimDevelopmentRecord(resolve(canonical,'.go-force-stop-command.json'),{id:randomUUID()});
 try{
 try{const info=await lstat(path);if(!info.isFile()||info.isSymbolicLink()||(info.mode&0o077))throw Error('强制停止记录权限不安全')}
 catch(error){if(error.code!=='ENOENT')throw error}
 const value={schema_version:1,id:randomUUID(),at:new Date().toISOString(),state:'pending',previous:state};
 const write=async proof=>{
 const temporary=path+'.'+randomUUID();
 const file=await open(temporary,constants.O_WRONLY|constants.O_CREAT|constants.O_EXCL|constants.O_NOFOLLOW,0o600);
 try{await file.writeFile(JSON.stringify(proof)+'\n');await file.sync()}finally{await file.close()}
 await rename(temporary,path);
 const directory=await open(canonical,'r');try{await directory.sync()}finally{await directory.close()}
 };
 await write(value);
 return {release:()=>lease.release(),cancel:async()=>{
  const current=JSON.parse(await readFile(path,'utf8'));
  if(current.id!==value.id||current.state!=='pending')return;
  current.state='cancelled';current.cancelled_at=new Date().toISOString();await write(current);
 }};
 }catch(error){await lease.release();throw error}
}

/** Recovery for an already running, older launcher. The private lease and an
 * authenticated/injected endpoint establish ownership; OS start times guard
 * against PID reuse. Only that launcher's captured descendants are signalled. */
export async function forceCloseRecordedController(path,{verify,graceMs=1000}={}){
 const owner=await readDevelopmentRecord(path);if(!owner)return;
 if(owner.pid===process.pid)throw Error('当前控制器必须通过自身退出流程关闭');
 if(typeof verify!=='function'||!await verify(owner))throw Error('开发控制器归属未确认，未发送信号');
 const list=async()=>{
  const {stdout}=await execute('ps',['-axo','pid=,ppid=,lstart=']);
  return stdout.trim().split('\n').flatMap(line=>{
   const m=line.trim().match(/^(\d+)\s+(\d+)\s+(.+)$/);return m?[{pid:Number(m[1]),parent:Number(m[2]),start:m[3]}]:[];
  });
 };
 const initial=await list(),root=initial.find(row=>row.pid===owner.pid);if(!root){await readDevelopmentRecord(path);return}
 const owned=[root],excluded=new Set([process.pid]);
 for(let i=0;i<owned.length;i++)for(const row of initial){if(row.parent===owned[i].pid&&!owned.some(v=>v.pid===row.pid)&&!excluded.has(row.pid))owned.push(row)}
 const currentOwner=await readDevelopmentRecord(path);
 if(!currentOwner||JSON.stringify(currentOwner)!==JSON.stringify(owner))throw Error('开发控制器记录已变化，未结束新实例');
 const send=async signal=>{
  const live=await list();
  for(const row of [...owned].reverse()){
   if(row.pid===process.pid||!live.some(v=>v.pid===row.pid&&v.start===row.start))continue;
   try{process.kill(row.pid,signal)}catch(error){if(error.code!=='ESRCH')throw error}
  }
 };
 await send('SIGTERM');
 const deadline=Date.now()+graceMs;
 while(processAlive(owner.pid)&&Date.now()<deadline)await new Promise(r=>setTimeout(r,25));
 await send('SIGKILL');
 for(let i=0;i<80&&processAlive(owner.pid);i++)await new Promise(r=>setTimeout(r,25));
 if(processAlive(owner.pid))throw Error('开发控制器尚未退出，请检查原终端');
 await readDevelopmentRecord(path);
}

/** A spawned desktop belongs to this launcher; force never waits on a dialog. */
export async function forceCloseDesktop(child,{graceMs=1000}={}){
 if(!child||child.exitCode!==null||child.signalCode!==null)return;
 const wait=async duration=>{
  const deadline=Date.now()+duration;
  while(child.exitCode===null&&child.signalCode===null&&Date.now()<deadline)await new Promise(r=>setTimeout(r,20));
  return child.exitCode!==null||child.signalCode!==null;
 };
 child.kill('SIGTERM');if(await wait(graceMs))return;
 child.kill('SIGKILL');if(!await wait(graceMs))throw Error('开发桌面进程仍未退出');
}
