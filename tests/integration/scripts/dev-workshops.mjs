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
import {existingDesktopState} from '../repos/fpl-core/packages/desktop-runtime/state.mjs';
import {developmentDesktopExecutable} from '../../../packages/desktop-runtime/development-app.mjs';
import {claimDesktopState, backendIdle} from '../repos/fpl-core/packages/desktop-runtime/lifecycle.mjs';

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
  const root=resolve(workspace,"repos", product.id), core=resolve(workspace,'repos/fpl-core');
  if(['video-editor','presentation-workshop','thought-workshop'].includes(product.id)&&!options.legacyPython){
    const {startNativeSource}=await import(pathToFileURL(resolve(core,'tests/integration/scripts/native-source.mjs')).href);
    return startNativeSource({root,product,options});
  }
  const runtime=resolve(root,'.runtime/hot-dev'), state=await existingDesktopState('dsh-'+product.id);
  const origin=`http://127.0.0.1:${product.webPort}`, backendOrigin=`http://127.0.0.1:${product.backendPort}`;
  const require=createRequire(resolve(root,'web/package.json'));
  await access(resolve(root,'.runtime/venv/bin/python'));
  await mkdir(runtime,{recursive:true,mode:0o700});
  const vite=await import(pathToFileURL(require.resolve('vite')).href);
  let backend, desktop, server, lease, closePromise, cookies=[], closing=false, restarting=false, queued=false, timer;
  const watchers=[];
  const log=await open(resolve(runtime,'backend.log'),'a',0o600);
  const secret=randomBytes(32).toString('hex');
  async function launchBackend() {
    backend=spawn(resolve(root,'.runtime/venv/bin/python'),['-m',product.module+'.cli','desktop','--state-root',state,'--port',String(product.backendPort)],{
      cwd:root,env:{...process.env,PYTHONPATH:[resolve(root,'python'),resolve(core,'python')].join(':'),FPL_DESKTOP_LAUNCH_SECRET:secret},stdio:['ignore',log.fd,log.fd],
    });
    backend.on('error',error=>console.error(`${product.id}: ${error.message}`));
    await ready(backendOrigin,backend,'dsh-'+product.id);
    const response=await fetch(backendOrigin+'/__desktop/session',{method:'POST',headers:{Origin:backendOrigin,'x-fpl-launch':secret}});
    if(!response.ok) throw Error('开发会话建立失败');
    cookies=response.headers.getSetCookie();
  }
  async function restartBackend() {
    if(closing) return;
    if(restarting) {queued=true;return;}
    restarting=true;
    try {
      // Keep long-running tasks intact; retry once idle instead of interrupting them.
      const restarted=await restartDevelopmentBackend({backend,
        idle:()=>backendIdle(backendOrigin,secret), stop:stopChild,
        launch:async()=>{if(!closing)await launchBackend();},
      });
      if(!restarted) {
        console.log(`${product.id}: 有活动任务，后端重载等待任务结束。`);
        timer=setTimeout(restartBackend,3000);return;
      }
      if(closing)return;
      console.log(`${product.id}: Python 已重载（页面与登录状态保留）。`);
      // Do not reload the page: preserve unsaved editor state and in-flight UI.
    } catch(error) {console.error(`${product.id}: 重载失败：${error.message}；稍后自动重试。`);if(!closing)timer=setTimeout(restartBackend,3000);}
    finally {restarting=false;if(queued){queued=false;timer=setTimeout(restartBackend,200);}}
  }
  async function shellClean() {
    if(!desktop || desktop.exitCode!==null || desktop.signalCode!==null)return true;
    return await new Promise((ok,fail)=>{
      const timer=setTimeout(()=>{desktop.off('message',receive);fail(Error('开发窗口状态检查超时'));},3000);
      function receive(message){if(message?.type==='switch-status'){clearTimeout(timer);desktop.off('message',receive);ok(!message.dirty);}}
      desktop.on('message',receive);desktop.send({type:'prepare-switch'});
    });
  }
  const close=()=>closePromise ||= (async()=>{
    closing=true;clearTimeout(timer);watchers.forEach(w=>w.close());
    await stopChild(desktop);await server?.close();await stopChild(backend);await log.close();await lease?.release();
  })();
  const canClose=async()=>{
    if(closing)return 'stopping';
    if(restarting || (childRunning(backend) && !await backendIdle(backendOrigin,secret)))return 'busy';
    if(!await shellClean())return 'dirty';
    return 'idle';
  };
  async function launchDesktop() {
    const desktopEnv={...process.env,FPL_HOT_DEV_URL:origin+'/core/',FPL_HOT_DEV_ID:product.id,FPL_HOT_DEV_TITLE:product.title,FPL_HOT_DEV_STATE:resolve(runtime,'electron'),FPL_HOT_DEV_BACKEND:backendOrigin,FPL_HOT_DEV_CONTROL:secret};
    delete desktopEnv.ELECTRON_RUN_AS_NODE;
    desktop=spawn(await desktopExecutable(product),[resolve(workspace,'scripts/dev-workshops-electron.mjs')],{
      cwd:root,env:desktopEnv,stdio:['ignore','inherit','inherit','ipc'],
    });
    desktop.on('error',error=>console.error(`${product.id}: 桌面启动失败：${error.message}`));
    desktop.send({type:'initial-session',cookies});
  }
  try {
    lease=await claimDesktopState(state,{mode:'hot-dev',onWait:status=>console.log(`${product.id}: 等待原实例（${status}）`),onSwitch:async()=>{
      const status=await canClose();
      if(status!=='idle')return {state:status};
      setTimeout(()=>void close().catch(error=>console.error(error.message)),50);
      return {state:'stopping'};
    }});
    // Reserve the backend port before starting; never reuse an existing application.
    const probe=httpServer();await new Promise((ok,fail)=>{probe.once('error',fail);probe.listen(product.backendPort,'127.0.0.1',ok);});await new Promise(r=>probe.close(r));
    await launchBackend();
    const proxy=developmentProxy(backendOrigin,origin);
    server=await vite.createServer({root:resolve(root,'web'),configFile:resolve(root,'web/vite.config.ts'),
      optimizeDeps:{esbuildOptions:{plugins:[{name:'core-source-imports',setup(build){
        build.onLoad({filter:/\.[cm]?[jt]sx?$/},async({path})=>{
          if(!path.startsWith(core+'/web/src/'))return;
          return {contents:sourceImports(await readFile(path,'utf8'),core),loader:path.endsWith('tsx')?'tsx':path.endsWith('ts')?'ts':'jsx'};
        });
      }}]}},
      define:{'import.meta.env.VITE_FPL_LOCAL_BRAND':JSON.stringify('1')},
      resolve:{alias:[
        {find:'@fpl/core-ui/assistant-ui',replacement:resolve(core,'web/src/features/assistant/ui/index.ts')},
        {find:/^@fpl\/core-ui\/assistant-styles\/(.*)$/,replacement:resolve(core,'web/src/features/assistant/ui')+'/$1'},
        {find:'@fpl/core-ui/assistant-model',replacement:resolve(core,'web/src/features/assistant/model/index.ts')},
        {find:'@fpl/core-ui/shell.css',replacement:resolve(core,'web/src/shared/shell/style.css')},
        {find:'@fpl/core-ui/shell',replacement:resolve(core,'web/src/shared/shell/index.ts')},
        {find:'@fpl/core-ui/files',replacement:resolve(core,'web/src/features/resources/ProductFilePicker.tsx')},
        {find:'@fpl/core-ui/style.css',replacement:resolve(core,'web/src/app/styles.css')},
        {find:'@fpl/core-ui',replacement:resolve(core,'web/src/embedded.tsx')},
      ],dedupe:['react','react-dom','@tanstack/react-query']},
      plugins:[{name:'workspace-core-source',enforce:'pre',transform(code,id){if(id.startsWith(core+'/web/src/'))return sourceImports(code,core);}},
        {name:'isolated-development-session',configureServer(viteServer){viteServer.middlewares.use((req,res,next)=>{
          if(!trustedRequest(req,origin)){res.statusCode=403;res.end('Development origin rejected');return;}
          // Document navigation receives only this isolated product's local session.
          const initialCookies=developmentSessionCookies(req,cookies);
          if(initialCookies.length)res.setHeader('Set-Cookie',initialCookies);
          next();
        });}}],
      server:{host:'127.0.0.1',port:product.webPort,strictPort:true,fs:{allow:[workspace]},
        proxy:Object.fromEntries(['/v1','/__desktop','/ready','/app-icon.svg','/core-assets','/brand','/providers'].map(path=>[path,proxy]))},
    });
    await server.listen();
    server.watcher.add(resolve(core,'web/src'));
    for(const directory of [resolve(root,'python'),resolve(core,'python')]) watchers.push(watch(directory,{recursive:true},(_event,name)=>{
      if(name && /\.py$/.test(String(name)) && !String(name).includes('__pycache__')){clearTimeout(timer);timer=setTimeout(restartBackend,400);}
    }));
    if(options.desktop) {
      await launchDesktop();
    }
    if(options.browser) spawn('open',[origin+'/core/'],{stdio:'ignore'}).on('error',()=>{});
    console.log(`${product.title}: ${origin}/core/  | 数据 ${state}`);
    lease.ready();
    return {id:product.id,url:origin+'/core/',state,close,canClose,
      async ensureStarted(next) {
        if(!childRunning(backend))await restartBackend();
        if(!childRunning(backend))throw Error(`${product.id}: 后端尚未恢复，请查看 backend.log`);
        if(next.desktop && !childRunning(desktop))await launchDesktop();
      },
      get backendRunning(){return childRunning(backend);},
      get desktopRunning(){return childRunning(desktop);},
      get closed(){return closing;}};
  } catch(error){await close();throw error;}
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
