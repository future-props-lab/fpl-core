/** Development leases coordinate launchers, never business data or save state. */
import {open,readFile,lstat,unlink,mkdir} from 'node:fs/promises';
import {dirname} from 'node:path';

export function processAlive(pid) {
  if(!Number.isInteger(pid)||pid<1)throw Error('开发控制记录 PID 无效');
  try{process.kill(pid,0);return true}
  catch(error){if(error.code==='ESRCH')return false;throw error}
}
export async function readDevelopmentRecord(path) {
  for(let attempt=0;attempt<20;attempt++)try {
    const info=await lstat(path);
    if(!info.isFile()||info.isSymbolicLink()||(info.mode&0o077))throw Error('开发控制记录权限不安全');
    const raw=await readFile(path,'utf8');
    let value;
    try{value=JSON.parse(raw)}catch(error){
      if(!raw&&Date.now()-info.mtimeMs<5000&&attempt<19){await new Promise(resolve=>setTimeout(resolve,50));continue}
      throw Error('开发控制记录不完整，请核对原开发进程后恢复',{cause:error});
    }
    if(processAlive(value.pid))return value;
    if(await readFile(path,'utf8')===raw)await unlink(path);
    return null;
  }catch(error){if(error.code==='ENOENT')return null;throw error}
}
export async function claimDevelopmentRecord(path,value) {
  await mkdir(dirname(path),{recursive:true,mode:0o700});
  const raw=JSON.stringify({...value,pid:process.pid});
  let file;
  for(let attempt=0;attempt<3;attempt++){
    try{file=await open(path,'wx',0o600);break}
    catch(error){
      if(error.code!=='EEXIST')throw error;
      if(await readDevelopmentRecord(path))throw Error('此应用已有热开发控制记录；请检查现有开发终端，勿同时启动第二个控制器');
    }
  }
  if(!file)throw Error('开发控制记录正在切换，请重试');
  try{await file.writeFile(raw);await file.sync()}finally{await file.close()}
  return {async release(){
    try{if(await readFile(path,'utf8')===raw)await unlink(path)}
    catch(error){if(error.code!=='ENOENT')throw error}
  }};
}
/** First Ctrl+C requests normal shutdown; a second explicitly selects force.
 * SIGHUP/SIGTERM never silently escalate. Callers inject the force operation. */
export function installDevelopmentShutdown(close,{force,stopped=()=>{},failed=error=>console.error(error.message),warn=message=>console.error(message),target=process}={}) {
  let flight,forceFlight,interrupted=false,forcing=false,finished=false;
  const done=()=>{if(!finished){finished=true;return stopped()}};
  const stop=()=>flight ||= Promise.resolve().then(close).then(done).catch(error=>{if(!forcing)return failed(error)}).finally(()=>{flight=undefined});
  const interrupt=()=>{
    if(force&&(interrupted||flight)){
      forcing=true;
      return forceFlight ||= Promise.resolve().then(()=>{warn('强制停止本地开发环境；未保存编辑可能丢失，待核对的远端任务记录会保留。');return force()}).then(done).catch(error=>{forcing=false;return failed(error)}).finally(()=>{forceFlight=undefined});
    }
    interrupted=true;
    if(force)warn('正在正常停止；如被任务或保存屏障拦住，再按一次 Ctrl+C 可强制关闭。');
    return stop();
  };
  const signals=['SIGINT','SIGTERM','SIGHUP'];
  for(const signal of signals)target.on(signal,signal==='SIGINT'?interrupt:stop);
  return ()=>{for(const signal of signals)target.off(signal,signal==='SIGINT'?interrupt:stop)};
}
