#!/usr/bin/env node
/** Source-based development through product public CLI entrypoints. */
import {spawn,execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {randomBytes} from 'node:crypto';
import {createRequire} from 'node:module';
import {access, mkdir, open, readFile, writeFile, unlink, lstat} from 'node:fs/promises';
import {watch} from 'node:fs';
import {resolve, dirname} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {createServer as httpServer} from 'node:http';
import {existingDesktopState} from '../repos/fpl-core/packages/js/runtime/desktop/state.mjs';
import {developmentDesktopExecutable} from '../../../packages/js/runtime/desktop/development-app.mjs';
import {claimDesktopState} from '../repos/fpl-core/packages/js/runtime/desktop/lifecycle.mjs';

export const workspace = resolve(dirname(fileURLToPath(import.meta.url)), '..');
export const products = [
  ['visual-workshop','fpl_visual','视觉创作工坊'],
  ['video-editor','fpl_video','视频剪辑工坊'],
  ['presentation-workshop','fpl_presentation','演示工坊'],
  ['thought-workshop','fpl_thought','思绪工坊'],
  ['galgame-workshop','fpl_galgame','Galgame 工坊'],
  ['audio-annotation','fpl_annotation','录音标注工坊'],
].map(([id,module,title],index)=>({id,module,title,backendPort:19660+index,webPort:19760+index}));
const controlRoot = resolve(process.env.FPL_HOT_DEV_CONTROL_ROOT || resolve(workspace,'.runtime/hot-dev'));
const record = resolve(controlRoot,'controller.json');
const delay = ms => new Promise(r=>setTimeout(r,ms));
const execute = promisify(execFile);

export function childRunning(child) {
  return Boolean(child && child.exitCode === null && child.signalCode === null);
}

export async function restartDevelopmentBackend({backend, idle, stop, launch}) {
  // An exited process has no tasks to protect and cannot answer a status probe.
  if (childRunning(backend) && !await idle()) return false;
  await stop(backend);
  await launch();
  return true;
}

export async function desktopExecutable(product) {
  return developmentDesktopExecutable({root:resolve(workspace,'repos',product.id),id:product.id,title:product.title});
}

// Only same-origin local clients can reach the authenticated development proxy.
export function trustedRequest(req, origin) {
  return req.headers.host === new URL(origin).host &&
    (!req.headers.origin || req.headers.origin === origin) &&
    req.headers['sec-fetch-site'] !== 'cross-site';
}
export function developmentSessionCookies(req, cookies) {
  if (!req.headers.accept?.includes('text/html') ||
      !/^\/(core|apps)(\/|\?|$)/.test(req.url)) return [];
  const session = cookies.find(cookie => /;\s*httponly(?:;|$)/i.test(cookie));
  if (!session) return [];
  const name = session.slice(0, session.indexOf('='));
  // A browser's current identity wins, even if it needs to sign in again.
  // Replaying the launch cookie would overwrite a completed manual login.
  if ((req.headers.cookie || '').split(';').some(cookie => cookie.trim().startsWith(name + '='))) return [];
  return cookies;
}
export function developmentProxy(backendOrigin, origin) {
  return {target:backendOrigin,changeOrigin:true,ws:true,configure(proxy){
    proxy.on('proxyReq',(out,req)=>{if(req.headers.origin===origin)out.setHeader('Origin',backendOrigin);});
    proxy.on('proxyRes',response=>{
      const location=response.headers.location;
      if(!location || response.statusCode<300 || response.statusCode>=400)return;
      const target=new URL(location,backendOrigin);
      if(target.origin===backendOrigin)response.headers.location=origin+target.pathname+target.search+target.hash;
    });
  }};
}
export function sourceImports(code, core) {
  return code.replace(/(['"])@(app|features|shared|platform|generated)\//g, (_match,quote,part)=>`${quote}${core}/web/src/${part}/`);
}
async function stopChild(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  child.kill('SIGTERM');
  for(let i=0;i<1800 && child.exitCode===null && child.signalCode===null;i++) await delay(100);
  if(child.exitCode===null && child.signalCode===null) throw Error(`进程 ${child.pid} 仍未停止，请检查日志；没有强制结束任务。`);
}
async function ready(origin, child, expected) {
  for(let i=0;i<200;i++) {
    if(child.exitCode!==null || child.signalCode!==null) throw Error('后端提前退出，请查看 backend.log');
    try {const response=await fetch(origin+'/ready',{signal:AbortSignal.timeout(1000)}); if(response.ok && (await response.json()).application===expected) return;} catch {}
    await delay(150);
  }
  throw Error('后端启动超时');
}
async function startProduct(product, options) {
  const root=resolve(workspace,'repos',product.id),core=resolve(workspace,'repos/fpl-core');
  if(product.id==='visual-workshop'){
    const {startSourceDevelopment}=await import(pathToFileURL(resolve(root,'scripts/source-development.mjs')).href);
    const bundledGo=resolve(workspace,'.runtime/toolchains/go1.27.4/go/bin/go');
    const go=process.env.FPL_GO_BINARY||await access(bundledGo).then(()=>bundledGo,()=> 'go');
    const dev=await startSourceDevelopment({coreRoot:core,port:product.webPort,desktop:options.desktop,go,goEnv:{GOPROXY:'off',GOTOOLCHAIN:'local',GOMODCACHE:resolve(workspace,'.runtime/go-mod-cache'),GOCACHE:resolve(workspace,'.runtime/go-build-cache')}});
    if(options.browser)spawn('open',[dev.url],{stdio:'ignore'}).on('error',()=>{});
    return {id:product.id,url:dev.url,state:'original Go application root',close:options=>dev.close({stopBackend:true,...options}),canClose:dev.canClose,ensureStarted:dev.ensureStarted,get closed(){return dev.closed},get backendRunning(){return dev.backendRunning},get desktopRunning(){return dev.desktopRunning}};
  }
  const {startNativeSource}=await import(pathToFileURL(resolve(core,'packages/js/runtime/desktop/native-source.mjs')).href);
  return startNativeSource({root,product,options});
}

async function existingController() {
  let raw,info;
  try {info=await lstat(record);raw=await readFile(record,'utf8');} catch(error){if(error.code==='ENOENT')return null;throw error;}
  if(!info.isFile()||info.isSymbolicLink()||(info.mode&0o077))throw Error('开发控制记录权限不安全');
  const value=JSON.parse(raw);
  if(!Number.isInteger(value.pid)||value.pid<1||!Number.isInteger(value.port)||typeof value.token!=='string')throw Error('开发控制记录无效');
  try{process.kill(value.pid,0);}catch(error){
    if(error.code!=='ESRCH')throw error;
    if(await readFile(record,'utf8')===raw)await unlink(record);
    return null;
  }
  return value;
}
async function main() {
  const args=process.argv.slice(2),command=['status','stop'].includes(args[0])?args.shift():'start';
  if(args.includes('--help')) {console.log('node scripts/dev-workshops.mjs [工坊名 ... | --all] [--desktop] [--browser]\n默认提供浏览器 URL；--desktop 同时打开桌面窗口，--browser 自动打开浏览器。\nnode scripts/dev-workshops.mjs status|stop');return;}
  if(command!=='start') {
    const saved=await existingController();
    if(!saved){console.log(JSON.stringify({running:false,applications:[]}));return;}
    const response=await fetch(`http://127.0.0.1:${saved.port}/${command}`,{method:command==='stop'?'POST':'GET',headers:{'x-dev-control':saved.token},signal:AbortSignal.timeout(3000)});
    if(!response.ok)throw Error('开发控制器身份校验失败');
    console.log(await response.text());return;
  }
  const names=args.filter(a=>!a.startsWith('--'));
  if(args.some(a=>a.startsWith('--')&&!['--all','--desktop','--browser'].includes(a)))throw Error('未知参数，请查看 --help');
  const selected=args.includes('--all')?products:products.filter(p=>names.includes(p.id));
  if(!selected.length || names.some(n=>!products.some(p=>p.id===n)))throw Error('请指定工坊名或 --all；可运行 --help');
  const savedController=await existingController();
  if(savedController){
    const saved=savedController;
    const response=await fetch(`http://127.0.0.1:${saved.port}/start`,{method:'POST',headers:{'x-dev-control':saved.token,'Content-Type':'application/json'},body:JSON.stringify({ids:selected.map(p=>p.id),desktop:args.includes('--desktop'),browser:args.includes('--browser')})});
    if(!response.ok)throw Error(await response.text());
    console.log(await response.text());return;
  }
  await mkdir(controlRoot,{recursive:true,mode:0o700});
  const active=[];let stopping=false;
  async function shutdown(){if(stopping)return;stopping=true;try{for(const item of active.filter(p=>!p.closed)){const state=await item.canClose();if(state!=='idle')throw Error(`${item.id}: ${state}，保留运行实例`);}for(const item of [...active].reverse())await item.close();await new Promise(r=>control.close(r));await unlink(record).catch(()=>{});process.exit(0);}catch(error){stopping=false;console.error(error.message);}}
  const token=randomBytes(32).toString('hex');
  let adding=false;
  const control=httpServer(async(req,res)=>{
    if(req.headers['x-dev-control']!==token){res.writeHead(403);res.end();return;}
    if(req.url==='/status'&&req.method==='GET'){res.end(JSON.stringify(active.filter(p=>!p.closed).map(({id,url,state,backendRunning,desktopRunning})=>({id,url,state,backendRunning,desktopRunning})),null,2));return;}
    if(req.url==='/stop'&&req.method==='POST'){res.end('正在停止热开发环境');void shutdown();return;}
    if(req.url==='/start'&&req.method==='POST'){
      if(adding||stopping){res.writeHead(409);res.end('开发控制器正在切换');return;}
      adding=true;
      try {
        let body='';for await(const chunk of req){body+=chunk;if(body.length>4096)throw Error('启动请求过大');}
        const options=JSON.parse(body);
        if(!Array.isArray(options.ids)||options.ids.some(id=>!products.some(p=>p.id===id)))throw Error('未知工坊');
        for(const product of products.filter(p=>options.ids.includes(p.id))){
          const existing=active.find(p=>p.id===product.id&&!p.closed);
          if(existing){await existing.ensureStarted(options);continue;}
          active.push(await startProduct(product,options));
        }
        res.end('热开发已启动，共用正式数据');
      }catch(error){res.writeHead(409);res.end(error.message);}finally{adding=false;}return;
    }
    res.writeHead(404);res.end();
  });
  // Exclusive control record prevents two launchers from overwriting one another.
  const lock=await open(record,'wx',0o600).catch(()=>{throw Error('已有开发控制记录，请先运行 status/stop；若启动异常退出，核实进程后移除 .runtime/hot-dev/controller.json。');});
  await new Promise(r=>control.listen(0,'127.0.0.1',r));
  await lock.writeFile(JSON.stringify({pid:process.pid,port:control.address().port,token}));await lock.close();
  process.on('SIGINT',()=>void shutdown());process.on('SIGTERM',()=>void shutdown());
  try {for(const product of selected)active.push(await startProduct(product,{desktop:args.includes('--desktop'),browser:args.includes('--browser')}));}
  catch(error){console.error(error.message);await shutdown();}
}
if(process.argv[1] && resolve(process.argv[1])===fileURLToPath(import.meta.url)) main().catch(error=>{console.error(error.message);process.exitCode=1;});
