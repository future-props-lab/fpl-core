/** Shared workspace controller; callers own their catalog and product startup adapters. */
import {randomBytes} from 'node:crypto';
import {access,mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import {createServer as httpServer} from 'node:http';
import {claimDevelopmentRecord,readDevelopmentRecord,installDevelopmentShutdown} from './development-controller.mjs';
import {controlSourceService,stopSourceService} from './native-source.mjs';
import {forceCloseRecordedController} from './forced-stop.mjs';

export async function sourceServiceStatus({root,items}) {
  const applications=[];
  for(const product of items){
    const directory=resolve(root,'repos',product.id);
    try{await access(resolve(directory,'.runtime/local-source.json'))}
    catch(error){if(error.code==='ENOENT')continue;throw error}
    const state=await controlSourceService(directory,'status');
    applications.push({id:product.id,...state});
  }
  return {running:applications.some(item=>item.running),applications};
}
export async function stopOrphanSourceServices({root,items,discard=false,force=false}) {
  const status=await sourceServiceStatus({root,items}),failures=[];
  for(const item of [...status.applications].reverse()){
    try{await stopSourceService(resolve(root,'repos',item.id),{discard,force})}
    catch(error){failures.push(`${item.id}: ${error.message}`)}
  }
  if(failures.length)throw Error('部分工坊未能正常停止：'+failures.join('；'));
  const result=await sourceServiceStatus({root,items});
  if(force&&result.running)throw Error('强制停止期间有服务重新启动；未将新实例报告为已停止，请重新查询状态');
  return result;
}
export async function forceStopLegacyEnvironment(saved,{root,items,recordPath}) {
  const status=await stopOrphanSourceServices({root,items,force:true});
  await forceCloseRecordedController(recordPath,{verify:async owner=>{
    if(owner.pid!==saved.pid||owner.token!==saved.token||owner.port!==saved.port)return false;
    const probe=await fetch(`http://127.0.0.1:${owner.port}/status`,{headers:{'x-dev-control':owner.token},signal:AbortSignal.timeout(1500)});return probe.ok;
  }});
  return status;
}
export async function configureInstalledAgentEngine(workspace) {
  if (process.env.FPL_AGENT_ENGINE_PYTHON || process.env.FPL_AGENT_ENGINE_SCRIPT) return;
  const root = resolve(workspace, 'repos/fpl-core');
  const python = resolve(root, '.runtime/engines/agent/.venv/bin/python');
  const script = resolve(root, 'engines/agent/engine.py');
  try { await Promise.all([access(python), access(script)]); }
  catch { return; }
  process.env.FPL_AGENT_ENGINE_PYTHON = python;
  process.env.FPL_AGENT_ENGINE_SCRIPT = script;
}


export function trustedControllerRequest(req,origin){
 return req.headers.host===new URL(origin).host && (!req.headers.origin||req.headers.origin===origin) && req.headers['sec-fetch-site']!=='cross-site';
}

export async function runWorkshopDevelopment({workspace,products,startProduct}, argv=process.argv.slice(2)) {
  const controlRoot=resolve(process.env.FPL_HOT_DEV_CONTROL_ROOT || resolve(workspace,'.runtime/hot-dev'));
  const record=resolve(controlRoot,'controller.json');
  const sourceStatus=options=>sourceServiceStatus({root:workspace,items:products,...options});
  const stopOrphans=options=>stopOrphanSourceServices({root:workspace,items:products,...options});
  const forceLegacy=saved=>forceStopLegacyEnvironment(saved,{root:workspace,items:products,recordPath:record});
  async function existingController(){
    const value=await readDevelopmentRecord(record);
    if(!value)return null;
    if(!Number.isInteger(value.pid)||value.pid<1||!Number.isInteger(value.port)||typeof value.token!=='string')throw Error('开发控制记录无效');
    return value;
  }
  const args=[...argv],command=['status','stop'].includes(args[0])?args.shift():'start';
  if(args.includes('--help')) {console.log('node scripts/dev-workshops.mjs [工坊名 ... | --all] [--desktop] [--browser]\n默认提供浏览器 URL；--desktop 同时打开桌面窗口，--browser 自动打开浏览器。六工坊均使用本应用的 Go 后端与进程内 Core。\nnode scripts/dev-workshops.mjs status|stop [--discard | --force]\n--force 明确强制结束本地窗口和服务，未保存编辑可能丢失；保留任务回执供后续核对。\n运行中首次 Ctrl+C 正常停止，再按一次 Ctrl+C 强制关闭。启动结果尚未确认时，两种停止均保留控制记录并要求核对后重试，不保证已停止。');return;}
  if(command!=='start') {
    if(args.some(arg=>!['--discard','--force'].includes(arg))||(command==='status'&&args.length))throw Error('未知参数，请查看 --help');
    const force=args.includes('--force');
    if(force)console.error('显式强制停止：将结束本地窗口及服务，未保存编辑可能丢失；远端结果仍需核对。');
    const saved=await existingController();
    if(!saved){
      const status=command==='stop'?await stopOrphans({discard:args.includes('--discard'),force}):await sourceStatus();
      console.log(JSON.stringify(status));return;
    }
    const suffix=force?'?force=1':command==='stop'&&args.includes('--discard')?'?discard=1':'';
    const response=await fetch(`http://127.0.0.1:${saved.port}/${command}${suffix}`,{method:command==='stop'?'POST':'GET',headers:{'x-dev-control':saved.token},signal:AbortSignal.timeout(command==='stop'?300000:3000)});
    if(force&&response.status===404){
      await response.text();
      // Recover a controller already running older JS. Backend force uses the
      // provider's authenticated status; launcher cleanup verifies its lease.
      const status=await forceLegacy(saved);
      console.log(JSON.stringify(status));return;
    }
    if(!response.ok)throw Error(await response.text());
    console.log(await response.text());return;
  }
  await configureInstalledAgentEngine(workspace);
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
  const active=[],startingIds=new Set(selected.map(product=>product.id)),pendingStarts=new Set(selected.map(product=>product.id));let stopping=false,forceStopping=false,controllerLease,normalFlight,forceFlight,forceEpoch=0,exitCode=0,terminal=false,finalizing=false;
  async function startSelected(product,options){
    startingIds.add(product.id);pendingStarts.add(product.id);
    try{
      const existing=active.find(item=>item.id===product.id&&!item.closed);
      if(existing)await existing.ensureStarted(options);
      else active.push(await startProduct(product,options));
    }finally{pendingStarts.delete(product.id)}
  }
  async function performShutdown({discard=false,force=false},epoch){
    const failures=[];
    for(const item of [...active].reverse()){
      if(item.closed)continue;
      try{await item.close({discard,force})}catch(error){failures.push(`${item.id}: ${error.message}`)}
    }
    if(force){
      try{await stopOrphans({items:products.filter(product=>startingIds.has(product.id)||active.some(item=>item.id===product.id)),force:true})}
      catch(error){failures.push(error.message)}
    }
    if(!force&&epoch!==forceEpoch)throw Error('关闭已由强制请求接管，请核对当前状态。');
    if(failures.length)throw Error('部分工坊未能'+(force?'强制':'正常')+'停止：'+failures.join('；')+(force?'':'\n再次按 Ctrl+C 或运行 node scripts/dev-workshops.mjs stop --force 可明确强制关闭。'));
    finalizing=true;
    try{await controllerLease?.release()}catch(error){finalizing=false;throw error}
    terminal=true;finalizing=false;stopping=true;
    control.close(()=>process.exit(exitCode));
  }
  async function shutdown({discard=false,force=false}={}){
    if(terminal)throw Error('开发控制器已完成关闭，不再接纳启动或强制停止；请核对提供方状态。');
    if(finalizing)throw Error('开发控制器正在完成关闭并释放租约，请核对结果后重试。');
    // A started callback may own a live backend before it returns its handle.
    // Keep the lease and require an explicit retry once that result is known.
    if(adding)throw Error('工坊正在启动（'+([...pendingStarts].join('、')||'启动请求尚未完成')+'），请等待结果并核对后重试停止；开发控制记录继续保留，未确认已停止。');
    if(force){
      if(forceFlight)return forceFlight;
      stopping=true;forceStopping=true;const epoch=++forceEpoch;
      forceFlight=performShutdown({discard,force},epoch).finally(()=>{
        forceFlight=undefined;forceStopping=false;stopping=terminal||finalizing||Boolean(normalFlight);
      });
      return forceFlight;
    }
    if(normalFlight||forceFlight)throw Error('正在停止');
    stopping=true;
    normalFlight=performShutdown({discard,force},forceEpoch).finally(()=>{
      normalFlight=undefined;stopping=terminal||finalizing||Boolean(forceFlight);
    });
    return normalFlight;
  }
  const token=randomBytes(32).toString('hex');
  // Publishing the lease also exposes /start. Keep additions fenced until the
  // initial products have either entered active or completed startup cleanup.
  let adding=true;
  const control=httpServer(async(req,res)=>{
    if(!trustedControllerRequest(req,'http://127.0.0.1:'+control.address().port)||req.headers['x-dev-control']!==token){res.writeHead(403);res.end();return;}
    if(req.url==='/status'&&req.method==='GET'){
      const status=active.filter(p=>!p.closed).map(({id,url,state,backendRunning,desktopRunning})=>({id,url,state,backendRunning,desktopRunning,starting:pendingStarts.has(id)}));
      for(const id of pendingStarts)if(!status.some(item=>item.id===id))status.push({id,state:'starting',starting:true,backendRunning:null,desktopRunning:false});
      res.end(JSON.stringify(status,null,2));return;
    }
    if(['/stop','/stop?discard=1','/stop?force=1'].includes(req.url)&&req.method==='POST'){try{await shutdown({discard:req.url.includes('discard=1'),force:req.url.includes('force=1')});res.end('热开发环境已停止')}catch(error){res.writeHead(409);res.end(error.message)}return;}
    if(req.url==='/start'&&req.method==='POST'){
      if(adding||stopping||finalizing||terminal){res.writeHead(409);res.end('开发控制器正在切换');return;}
      adding=true;
      try {
        let body='';for await(const chunk of req){body+=chunk;if(body.length>4096)throw Error('启动请求过大');}
        const options=JSON.parse(body);
        if(!Array.isArray(options.ids)||options.ids.some(id=>!products.some(p=>p.id===id)))throw Error('未知工坊');
        for(const product of products.filter(p=>options.ids.includes(p.id))){
          await startSelected(product,options);
        }
        res.end('热开发已启动，共用正式数据');
      }catch(error){res.writeHead(409);res.end(error.message);}finally{adding=false;}return;
    }
    res.writeHead(404);res.end();
  });
  // Exclusive control record prevents two launchers from overwriting one another.
  await new Promise(r=>control.listen(0,'127.0.0.1',r));
  try{controllerLease=await claimDevelopmentRecord(record,{port:control.address().port,token})}
  catch(error){control.close();throw error}
  installDevelopmentShutdown(()=>shutdown(),{force:()=>shutdown({force:true})});
  try {for(const product of selected)await startSelected(product,{desktop:args.includes('--desktop'),browser:args.includes('--browser')});}
  catch(error){exitCode=1;adding=false;if(!forceStopping){console.error(error.message);await shutdown();}}
  finally{adding=false;pendingStarts.clear();}
}
