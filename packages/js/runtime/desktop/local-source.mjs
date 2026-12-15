/** Explicit native application control shared by source and desktop entrypoints. */
import {readFile,lstat,mkdir,open} from 'node:fs/promises';
import {execFile,spawn} from 'node:child_process';
import {promisify} from 'node:util';
import {isAbsolute,resolve} from 'node:path';
import {developmentDesktopExecutable} from './development-app.mjs';
const execute=promisify(execFile);

async function readManifest(path) {
 const info=await lstat(path);
 if(!info.isFile()||info.isSymbolicLink()||(info.mode&0o077))throw Error('需要私有常规运行配置');
 return readFile(path,'utf8');
}

// A start command can reuse an existing instance on a different port. Bind
// this attempt to the first running boot observed via the authenticated CLI.
export function createLocalSourceGuard({applicationId,instance,port,manifest,configText}) {
 if(!Number.isInteger(port)||port<1024||port>65535)throw Error('端口无效');
 if(!applicationId||typeof instance!=='string'||!instance)throw Error('本工坊数据归属无法确认');
 const origin=`http://127.0.0.1:${port}`;
 let boot;
 function ready(state) {
  if(state?.schema_version!==1||state.runtime!=='go'||state.service!==applicationId||
    state.instance!==instance||typeof state.running!=='boolean'||typeof state.ready!=='boolean') {
   throw Error('本工坊服务身份或状态不匹配，请查询现有状态');
  }
  if(!state.running) {
   // During an unconfirmed cold start, status can legitimately have no boot yet.
   if(!boot&&!state.ready&&!state.origin&&!state.boot_id)return false;
   throw Error('本工坊运行实例已停止或状态不一致，请重新核对');
  }
  if(state.origin!==origin) {
   const actual=typeof state.origin==='string'&&/^http:\/\/127\.0\.0\.1:(\d{1,5})$/.exec(state.origin);
   throw Error(`本工坊运行地址与配置端口 ${port} 不一致${actual?'，实际端口为 '+actual[1]:''}。请查询状态并核对配置。`);
  }
  if(typeof state.boot_id!=='string'||!state.boot_id||(boot&&state.boot_id!==boot)) {
   throw Error('本工坊运行实例已改变或无法确认，请重新核对');
  }
  boot=state.boot_id;
  return state.ready;
 }
 return {
  ready,
  async confirm(cli) {
   if(!boot||!ready(await cli('status')))throw Error('本工坊尚未就绪');
   if(await readManifest(manifest)!==configText)throw Error('启动期间运行配置已改变，请重新核对');
   return origin+'/__desktop/entry';
  },
 };
}

export async function runLocalSource(config,args=process.argv.slice(2)) {
 const action=args.shift()||'status';let manifest=resolve(config.root,'.runtime/local-source.json');
 const discard=args.includes('--discard');args=args.filter(arg=>arg!=='--discard');
 if(discard&&action!=='stop')throw Error('--discard 只适用于 stop');
 if(args.length){if(args.length!==2||args[0]!=='--runtime')throw Error('用法: start|open|status|stop|resume [--runtime <私有配置>] [--discard]');manifest=resolve(args[1]);}
 if(!['start','open','status','stop','resume'].includes(action))throw Error('不支持的本地源码操作');
 const configText=await readManifest(manifest);
 const q=JSON.parse(configText);
 const keys=['mode','version','application','application_binary','application_root','application_port','web_root','environment'];
 if(q.version!==2||q.mode!=='embedded'||q.application!==config.applicationId||keys.some(key=>!(key in q))||Object.keys(q).some(key=>!keys.includes(key)&&key!=='identity_issuer'))throw Error('运行配置不属于本工坊的 Go 进程内模式');
 if(q.identity_issuer!==undefined&&!['','http://127.0.0.1:18080','http://127.0.0.1:18081'].includes(q.identity_issuer))throw Error('账号中心地址未登记');
 for(const key of ['application_binary','application_root','web_root'])if(typeof q[key]!=='string'||!isAbsolute(q[key]))throw Error('需要明确的绝对路径');
 if(!Number.isInteger(q.application_port)||q.application_port<1024||q.application_port>65535)throw Error('端口无效');
 if(!q.environment||Array.isArray(q.environment)||typeof q.environment!=='object')throw Error('引擎配置无效');
 for(const [key,value] of Object.entries(q.environment))if(!/^FPL_[A-Z_]+$/.test(key)||typeof value!=='string'||(value&&!isAbsolute(value)))throw Error('引擎配置无效');
 const owner=JSON.parse(await readFile(resolve(q.application_root,'go-owner.json'),'utf8'));
 if(owner.application_id!==config.applicationId||owner.runtime!=='go'||owner.embedded_core!==true)throw Error('已有数据尚未显式迁入 Go 进程内模式；未创建替代账号');
 const env={...process.env,...q.environment,FPL_IDENTITY_ISSUER:q.identity_issuer||process.env.FPL_IDENTITY_ISSUER||''};
 const cli=async operation=>{const args=[operation,'--data-root',q.application_root];if(operation==='stop'&&discard)args.push('--discard');if(operation==='start')args.push('--port',String(q.application_port),'--web-root',q.web_root);try{return JSON.parse((await execute(q.application_binary,args,{cwd:config.root,env,timeout:240000,maxBuffer:1<<20})).stdout);}catch(error){throw Error((error.stderr||error.message).trim());}};
 if(action==='stop'||action==='resume')return console.log(JSON.stringify({application:await cli(action)}));
 if(action==='status')return console.log(JSON.stringify({mode:'embedded',application:await cli('status')}));
 const guard=createLocalSourceGuard({applicationId:config.applicationId,instance:owner.instance,port:q.application_port,manifest,configText});
 if(!guard.ready(await cli('start')))throw Error('本工坊尚未就绪');
 const electron=action==='open'?await developmentDesktopExecutable({root:config.root,id:config.applicationId.slice(4),title:config.title}):null;
 const url=await guard.confirm(cli);
 if(action==='open'){
  const state=resolve(q.application_root,'desktop');await mkdir(state,{recursive:true,mode:0o700});const log=await open(resolve(state,'desktop.log'),'a',0o600);
  try{
   const desktopEnv={...env,FPL_APPLICATION_LOCAL_URL:url,FPL_APPLICATION_LOCAL_STATE:state,FPL_APPLICATION_RUNTIME:manifest};delete desktopEnv.ELECTRON_RUN_AS_NODE;
   const child=spawn(electron,[resolve(config.root,'desktop/main.mjs')],{cwd:config.root,env:desktopEnv,detached:true,stdio:['ignore',log.fd,log.fd]});
   await new Promise((ok,fail)=>{child.once('spawn',ok);child.once('error',fail);});child.unref();
  }finally{await log.close();}
 }
 console.log(JSON.stringify({ready:true,url}));
}
