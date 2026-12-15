import {closeWindow, stopService} from './close-window.mjs';
/** Existing Electron source shell for the verified Go local workspace. */
import {app,BrowserWindow,dialog,Menu,nativeImage,shell} from 'electron';
import {mkdirSync,existsSync} from 'node:fs';
import {readFile,lstat} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {isAbsolute,resolve} from 'node:path';
import {configureDesktopPermissions} from './permissions.mjs';
export async function runDesktop(config) {
const runtimePath=process.env.FPL_APPLICATION_RUNTIME || config.runtimePath || resolve(config.root,'.runtime/local-source.json');
const runtimeStat=await lstat(runtimePath);
if(!runtimeStat.isFile()||runtimeStat.isSymbolicLink()||(runtimeStat.mode&0o077))throw Error('运行配置必须是私有常规文件');
const runtime=JSON.parse(await readFile(runtimePath,'utf8'));
if(runtime.version!==2||runtime.mode!=='embedded'||runtime.application!==config.applicationId||!isAbsolute(runtime.application_root)||!isAbsolute(runtime.application_binary))throw Error('需要本工坊的进程内 Core 运行配置');
if(!process.env.FPL_APPLICATION_LOCAL_URL){
 const {stdout}=await promisify(execFile)(process.execPath,[resolve(config.root,'scripts/local-source.mjs'),'start','--runtime',runtimePath],{cwd:config.root,timeout:240000,maxBuffer:1<<20});
 const started=JSON.parse(stdout);if(!started.ready)throw Error('本工坊尚未就绪');
}
const target=new URL(process.env.FPL_APPLICATION_LOCAL_URL || `http://127.0.0.1:${runtime.application_port}/__desktop/entry`);
const state=process.env.FPL_APPLICATION_LOCAL_STATE || resolve(runtime.application_root,'desktop');
if(!/^http:\/\/127\.0\.0\.1:\d+$/.test(target.origin)||target.pathname!=='/__desktop/entry'||!isAbsolute(state)||target.origin!==`http://127.0.0.1:${runtime.application_port}`)throw Error('窗口与本工坊后端归属不符');
const execute=promisify(execFile);
async function service(action,...extra){const {stdout}=await execute(runtime.application_binary,[action,'--data-root',runtime.application_root,...extra],{env:{...process.env,...runtime.environment,FPL_IDENTITY_ISSUER:runtime.identity_issuer||process.env.FPL_IDENTITY_ISSUER||''},timeout:240000,maxBuffer:1<<20});return JSON.parse(stdout)}
mkdirSync(state,{recursive:true,mode:0o700});
app.setName(config.title);app.setPath('userData',state);
if(!app.requestSingleInstanceLock())app.quit();
else{
 let window,closing=false,allowed=false;
 app.on('second-instance',()=>{window?.show();window?.focus()});
 app.on('window-all-closed',()=>app.quit());
 void app.whenReady().then(async()=>{
  const brand=config.icon || resolve(config.root,'.runtime/assets/brand/'+config.applicationId.slice(4)+'-mark.png');
  const icon=existsSync(brand)?nativeImage.createFromPath(brand):undefined;
  if(process.platform==='darwin'&&icon&&!icon.isEmpty())app.dock.setIcon(icon);
  Menu.setApplicationMenu(Menu.buildFromTemplate([{label:app.name,submenu:[{role:'quit'}]},{role:'editMenu'},{role:'viewMenu'},{role:'windowMenu'}]));
  window=new BrowserWindow({title:app.name,icon,width:1440,height:960,minWidth:390,minHeight:540,webPreferences:{nodeIntegration:false,contextIsolation:true,sandbox:true}});
  configureDesktopPermissions(window.webContents.session,target.origin);
  window.webContents.on('will-navigate',(event,url)=>{if(new URL(url).origin!==target.origin)event.preventDefault()});
  window.webContents.setWindowOpenHandler(({url})=>{
   const u=new URL(url);if(u.origin===target.origin)void window.loadURL(url);else if(u.protocol==='https:')void shell.openExternal(url);return{action:'deny'};
  });
  let stoppingService = false, discardRequested = false;
  process.on('message',message=>{if(message?.type==='fpl:close'){stoppingService = true;discardRequested = message.discard === true;window.close()}});
  // The development controller can disappear with its terminal. IPC loss is
  // an ordinary saved close, never permission to discard a draft.
  process.on('disconnect',()=>{stoppingService = true;window.close()});
  const saveEditors=(discard=false)=>window.webContents.executeJavaScript(`(async()=>{
    if(location.pathname.startsWith('/__desktop/'))return;
    const request={application:${JSON.stringify(config.applicationId)},pending:[],discard:${discard}};
    window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));
    if(!request.pending.length)throw Error('页面保存入口尚未就绪');
    const results=await Promise.allSettled(request.pending);
    const resumes=results.filter(result=>result.status==='fulfilled').map(result=>result.value);
    let resumed=false;
    window.__fplNativeResumeEditorSession=async()=>{if(resumed)return;resumed=true;await Promise.allSettled(resumes.map(resume=>Promise.resolve().then(resume)))};
    const failed=results.find(result=>result.status==='rejected');
    if(failed){await window.__fplNativeResumeEditorSession();throw new Error(results.filter(result=>result.status==='rejected').map(result=>String(result.reason?.message || result.reason)).join('\\n'))}
   })()`);
  const ownsBackend = process.env.FPL_HOT_DEV_MANAGED !== '1';
  // A confirmed save or an explicit discard has already handled beforeunload.
  window.webContents.on('will-prevent-unload', event => {
    if (allowed) event.preventDefault();
  });
  const finishClose = () => {
    allowed = true;
    window.close();
  };
  const closeNow = async () => {
    if (closing) return;
    closing = true;
    try {
      const stop = ownsBackend || stoppingService;
      let saved = false;
      await closeWindow({
        save: async () => { await saveEditors(); saved = true; },
        discard: () => saveEditors(true),
        stop: stop ? () => stopService(service, false) : undefined,
        resume: async () => {
          if (stop) await service('resume').catch(error => console.error(error.message));
          await window.webContents.executeJavaScript('window.__fplNativeResumeEditorSession?.()');
          stoppingService = false;
          process.send?.({type:'fpl:close-cancelled'});
        },
        confirm: async error => {
          if (discardRequested) return true;
          const result = await dialog.showMessageBox(window, {
            type: 'warning', message: saved ? '当前窗口已保存，服务退出尚未完成。重试停止？' : stop ? '保存或关闭确认尚未完成，仍然停止服务？' : '保存或关闭确认尚未完成，仍然关闭？',
            detail: saved ? String(error.message) : String(error.message) + '\n继续可能丢失尚未保存的编辑。',
            buttons: [saved ? '返回应用' : '返回编辑', saved ? '重试停止' : stop ? '仍然停止' : '仍然关闭'], defaultId: 0, cancelId: 0, noLink: true,
          });
          return result.response === 1;
        },
        finish: finishClose,
      });
    } catch (error) {
      console.error(error.message);
      process.send?.({type:'fpl:close-cancelled',error:String(error.message)});
    } finally { closing = false; stoppingService = false; discardRequested = false; }
  };
  window.on('close',event=>{
   if(allowed)return;
   event.preventDefault();
   if(closing)return;
   void closeNow().catch(error => console.error(error.message));
  });
  await window.loadURL(target.href);
 }).catch(error=>{console.error(error.message);app.exit(1)});
}

}
