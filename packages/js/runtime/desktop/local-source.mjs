/** Explicit native application control shared by source and desktop entrypoints. */
import {readFile,lstat,mkdir,open} from 'node:fs/promises';
import {execFile,spawn} from 'node:child_process';
import {promisify} from 'node:util';
import {isAbsolute,resolve} from 'node:path';
import {developmentDesktopExecutable} from './development-app.mjs';
const execute=promisify(execFile);
export async function runLocalSource(config,args=process.argv.slice(2)) {
 const action=args.shift()||'status';let manifest=resolve(config.root,'.runtime/local-source.json');
 const discard=args.includes('--discard');args=args.filter(arg=>arg!=='--discard');
 if(discard&&action!=='stop')throw Error('--discard 只适用于 stop');
 if(args.length){if(args.length!==2||args[0]!=='--runtime')throw Error('用法: start|open|status|stop|resume [--runtime <私有配置>] [--discard]');manifest=resolve(args[1]);}
 if(!['start','open','status','stop','resume'].includes(action))throw Error('不支持的本地源码操作');
 const info=await lstat(manifest);if(!info.isFile()||info.isSymbolicLink()||(info.mode&0o077))throw Error('需要私有常规运行配置');
 const q=JSON.parse(await readFile(manifest,'utf8'));
 const keys=['mode','version','application','application_binary','application_root','application_port','web_root','environment'];
 if(q.version!==2||q.mode!=='embedded'||q.application!==config.applicationId||keys.some(key=>!(key in q))||Object.keys(q).some(key=>!keys.includes(key)))throw Error('运行配置不属于本工坊的 Go 进程内模式');
 for(const key of ['application_binary','application_root','web_root'])if(typeof q[key]!=='string'||!isAbsolute(q[key]))throw Error('需要明确的绝对路径');
 if(!Number.isInteger(q.application_port)||q.application_port<1024||q.application_port>65535)throw Error('端口无效');
 if(!q.environment||Array.isArray(q.environment)||typeof q.environment!=='object')throw Error('引擎配置无效');
 for(const [key,value] of Object.entries(q.environment))if(!/^FPL_[A-Z_]+$/.test(key)||typeof value!=='string'||(value&&!isAbsolute(value)))throw Error('引擎配置无效');
 const owner=JSON.parse(await readFile(resolve(q.application_root,'go-owner.json'),'utf8'));
 if(owner.application_id!==config.applicationId||owner.runtime!=='go'||owner.embedded_core!==true)throw Error('已有数据尚未显式迁入 Go 进程内模式；未创建替代账号');
 const env={...process.env,...q.environment};
 const cli=async operation=>{const args=[operation,'--data-root',q.application_root];if(operation==='stop'&&discard)args.push('--discard');if(operation==='start')args.push('--port',String(q.application_port),'--web-root',q.web_root);try{return JSON.parse((await execute(q.application_binary,args,{cwd:config.root,env,timeout:240000,maxBuffer:1<<20})).stdout);}catch(error){throw Error((error.stderr||error.message).trim());}};
 if(action==='stop'||action==='resume')return console.log(JSON.stringify({application:await cli(action)}));
 if(action==='status')return console.log(JSON.stringify({mode:'embedded',application:await cli('status')}));
 const result=await cli('start');if(!result.ready)throw Error('本工坊尚未就绪');
 const url=`http://127.0.0.1:${q.application_port}/__desktop/entry`;
 if(action==='open'){
  const state=resolve(q.application_root,'desktop');await mkdir(state,{recursive:true,mode:0o700});const log=await open(resolve(state,'desktop.log'),'a',0o600);
  const desktopEnv={...env,FPL_APPLICATION_LOCAL_URL:url,FPL_APPLICATION_LOCAL_STATE:state,FPL_APPLICATION_RUNTIME:manifest};delete desktopEnv.ELECTRON_RUN_AS_NODE;
  const child=spawn(await developmentDesktopExecutable({root:config.root,id:config.applicationId.slice(4),title:config.title}),[resolve(config.root,'desktop/main.mjs')],{cwd:config.root,env:desktopEnv,detached:true,stdio:['ignore',log.fd,log.fd]});
  try{await new Promise((ok,fail)=>{child.once('spawn',ok);child.once('error',fail);});child.unref();}finally{await log.close();}
 }
 console.log(JSON.stringify({ready:true,url}));
}
