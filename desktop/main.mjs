import {randomUUID} from 'node:crypto';
/** Core owns the shell. Workbenches retain independent services and data. */
import {app,BrowserWindow,ipcMain,dialog,shell,session} from 'electron';
import {fileURLToPath,pathToFileURL} from 'node:url';
import {dirname,join,resolve} from 'node:path';
import {readFile,mkdir,rm} from 'node:fs/promises';
import {RuntimeManager} from './runtime-manager.js';
import {SetupAuthorization} from './setup-authorization.js';
import {applicationCatalogSchema,cacheApplication} from './app-distribution.js';
import {runProgram} from './runtime-bootstrap.js';
import {configureDesktopPermissions} from './permissions.mjs';
const here=dirname(fileURLToPath(import.meta.url));
const config=JSON.parse(await readFile(join(here,'config.json'),'utf8'));
const resources=resolve(here,'..');
app.setName('Future Props Lab');
app.setPath('userData',process.env.FPL_HUB_STATE_ROOT||join(app.getPath('appData'),'Future Props Lab'));
if(!app.requestSingleInstanceLock()){app.quit();}else{void start().catch(e=>{dialog.showErrorBox('Future Props Lab',String(e));app.quit();});}
async function start(){
  await app.whenReady();
  const root=app.getPath('userData'), data=join(root,'data'), runtimeRoot=join(root,'runtime');
  await mkdir(root,{recursive:true,mode:0o700});
  // Deliberately isolated from old desktop profiles and global DSH configuration.
  process.env.DSH_FPL_DATA_ROOT=data;
  process.env.DSH_FPL_STORAGE_CONFIG=join(root,'storage-locator.json');
  const python=join(resources,'python/bin/python3'),web=join(resources,'web');
  const coreRoot=join(data,'core'),origin='http://127.0.0.1:'+config.port;
  const coreCommand=args=>runProgram(python,['-m','dsh_core_worker.cli',...args,'--root',coreRoot,'--web-root',web,'--port',String(config.port)],resources,undefined,{PYTHONPATH:'',PYTHONNOUSERSITE:'1'});
  await coreCommand(['start','--no-open']);
  const manager=new RuntimeManager(runtimeRoot),id='dsh-thought-workshop';
  const catalog=applicationCatalogSchema.parse(JSON.parse(await readFile(join(here,'catalog.json'),'utf8')));
  const entry=catalog.applications.find(e=>e.id===id);
  const cached=join(runtimeRoot,'selected-thought.json');
  let manifest;
  try{manifest=pathToFileURL(JSON.parse(await readFile(cached,'utf8')).path);}catch(e){if(e.code!=='ENOENT')throw e;}
  manager.register({id,endpoint:'http://127.0.0.1:'+config.thoughtPort,manifest,installation:pathToFileURL(join(root,'absent.json'))});
  manager.register({id:'core',endpoint:origin,manageService:false,installation:pathToFileURL(join(root,'absent-core.json'))});
  await manager.recoverUninstall(id);
  let downloadController,work,downloadError,awaitingApproval=false,connecting=false;
  const authorization=new SetupAuthorization(manager,async()=>{},'FPL 桌面应用中心');
  const windows=new Map();
  async function showPage(url,application){
    const target=new URL(url),allowed=application==='core'?origin:'http://127.0.0.1:'+config.thoughtPort;
    if(target.origin!==allowed)throw new Error('应用入口来源不匹配');
    let window=windows.get(application);
    if(window&&!window.isDestroyed()){if(application==='core')await window.loadURL(url);else if(url.includes('?import=desktop'))await window.webContents.executeJavaScript(`sessionStorage.setItem('fpl-import-backup','1');window.dispatchEvent(new Event('fpl:import-backup'))`);window.show();return;}
    window=new BrowserWindow({title:application==='core'?'FPL Core':'思绪工坊',width:1380,height:940,webPreferences:{nodeIntegration:false,contextIsolation:true,sandbox:true,partition:'persist:fpl-hub-'+application}});
    configureDesktopPermissions(window.webContents.session,allowed);
    window.webContents.on('will-navigate',(event,next)=>{if(![allowed,origin].includes(new URL(next).origin))event.preventDefault();});
    window.webContents.setWindowOpenHandler(({url:next})=>{const u=new URL(next);if(u.protocol==='https:')void shell.openExternal(next);return {action:'deny'};});
    windows.set(application,window);await window.loadURL(url);
  }
  async function openCore(path,partition='persist:fpl-hub-core',show=true){
    const ticket=join(root,'launch-ticket-'+randomUUID()+'.json');
    try{
      await coreCommand(['dashboard','--no-open','--output',ticket]);
      const value=JSON.parse(await readFile(ticket,'utf8'));
      const ticketValue=new URLSearchParams(new URL(value.url).hash.slice(1)).get('ticket');
      const response=await session.fromPartition(partition).fetch(origin+'/v1/session',{
        method:'POST',headers:{Origin:origin,'Content-Type':'application/json'},body:JSON.stringify({ticket:ticketValue})});
      if(!response.ok)throw new Error('Core 本机会话建立失败');
      if(show)await showPage(path||origin,'core');
    }finally{await rm(ticket,{force:true});}
  }
  const center=new BrowserWindow({title:'Future Props Lab',width:1160,height:800,minWidth:760,minHeight:540,webPreferences:{preload:join(here,'preload.cjs'),nodeIntegration:false,contextIsolation:true,sandbox:true}});
  center.webContents.on('will-navigate',event=>event.preventDefault());
  center.webContents.setWindowOpenHandler(()=>({action:'deny'}));
  const centerUrl=pathToFileURL(join(here,'index.html')).href;
  ipcMain.handle('fpl-applications',async(event,action)=>{
    if(event.sender!==center.webContents||event.senderFrame!==center.webContents.mainFrame||event.senderFrame.url!==centerUrl)throw new Error('不可信应用控制来源');
    if(action==='status'){
      const status=(await manager.status()).find(s=>s.id===id);
      return {...status,operating:!!work,downloading:!!downloadController,awaitingApproval,connecting,step:downloadError||(downloadController?'正在下载并校验思绪工坊':status.step)};
    }
    if(action==='install'){
      if(work)throw new Error('安装正在进行');
      if(!entry)throw new Error('此候选尚未配置思绪工坊下载源');
      downloadError=undefined;downloadController=new AbortController();
      work=(async()=>{
        try{
          const result=await cacheApplication(runtimeRoot,entry,downloadController.signal,config.allowLoopback===true);
          manager.setManifest(id,result.url);
          const {privateJson}=await import('./runtime-files.js');
          await privateJson(cached,{path:fileURLToPath(result.url)});
          downloadController=undefined;
          await manager.install(id);await manager.wait(id);
        }catch(e){downloadError=e.message;}finally{work=undefined;downloadController=undefined;}
      })();return;
    }
    if(action==='uninstall'){
      if(work)throw new Error('应用操作正在进行');
      const choice=await dialog.showMessageBox(center,{type:'question',message:'卸载思绪工坊？',detail:'系统将保存已打开的文档并停止本应用任务。程序将移除，文档、附件和草稿保留。保存或停止失败时暂停卸载。',buttons:['卸载并保留数据','取消'],defaultId:1,cancelId:1});
      if(choice.response!==0)return;
      downloadError=undefined;
      work=manager.uninstall(id,async()=>{
        const ownedSession=session.fromPartition('persist:fpl-hub-thought');
        for(const target of BrowserWindow.getAllWindows())if(target.webContents.session===ownedSession)target.destroy();
        windows.delete('thought');
      }).catch(error=>{downloadError=error.message;}).finally(()=>{work=undefined;});
      return;
    }
    if(action==='cancel'){downloadController?.abort();manager.cancel(id);return;}
    if(action==='core'){await openCore();return;}
    if(action==='open'||action==='import'){if(!(await manager.record(id))?.account)throw new Error('请先连接 Core 账号');if(work||connecting)throw new Error('应用正在操作');await manager.start(id);await openCore(undefined,'persist:fpl-hub-thought',false);await showPage('http://127.0.0.1:'+config.thoughtPort+'/apps/thought-workshop'+(action==='import'?'?import=desktop':''),'thought');return;}
    if(action==='authorize'){if(connecting||work)throw new Error('连接操作正在进行');connecting=true;try{const request=await authorization.begin([id]);awaitingApproval=true;await openCore(request.url);}finally{connecting=false;}return;}
    if(action==='finishAuthorization'){if(connecting||work)throw new Error('连接操作正在进行');connecting=true;try{const result=await authorization.finish();awaitingApproval=result.status==='pending';}finally{connecting=false;}return;}
    throw new Error('未知应用操作');
  });
  await center.loadURL(centerUrl);
  app.on('activate',()=>{if(!center.isDestroyed())center.show();});
  // Closing windows leaves running work intact. Shutdown remains a separate user action.
  app.on('window-all-closed',()=>{});
  app.on('before-quit',event=>{if(work){event.preventDefault();dialog.showErrorBox('Future Props Lab','应用操作仍在进行，请等待完成或处理阻塞原因。');}});
}
