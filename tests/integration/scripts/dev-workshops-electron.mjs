/** Development-only desktop shell; backend lifecycle belongs to the workspace runner. */
import {createRequire} from 'node:module';
import {existsSync} from 'node:fs';
import {resolve} from 'node:path';
import {configureDesktopPermissions} from '../repos/fpl-core/packages/js/runtime/desktop/permissions.mjs';
import {startDesktopInteractions} from './dev-workshops-interaction.mjs';
import {installDesktopSession} from './dev-workshops-session.mjs';
const require=createRequire(resolve(process.cwd(),'desktop/package.json'));
const {app,BrowserWindow,dialog,Menu,nativeImage,shell}=require('electron');
const origin=new URL(process.env.FPL_HOT_DEV_URL).origin;
if(!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin))throw Error('Only loopback development URLs are supported');
app.setName(process.env.FPL_HOT_DEV_TITLE);
app.setPath('userData',process.env.FPL_HOT_DEV_STATE);
if(!app.requestSingleInstanceLock())app.quit();
else {
  let window;
  const launchSession=new Promise((resolve,reject)=>{
    const timer=setTimeout(()=>reject(Error('开发启动会话交接超时')),10000);
    process.on('message',message=>{
      if(message?.type==='initial-session'){clearTimeout(timer);resolve(message.cookies);}
    });
  });
  process.on('message', async message=>{
    if(message?.type!=='prepare-switch')return;
    try {
      const dirty=window && !window.isDestroyed() ? await window.webContents.executeJavaScript(`(() => { const e=new Event('beforeunload',{cancelable:true});window.dispatchEvent(e);return e.defaultPrevented; })()`) : false;
      if(dirty){window.show();window.focus();}
      process.send?.({type:'switch-status',dirty});
    } catch {process.send?.({type:'switch-status',dirty:true});}
  });
  app.on('second-instance',()=>{window?.show();window?.focus();});
  // Finish loading this ESM entry before Electron emits ready.
  void app.whenReady().then(async()=>{
  const brandIcon=resolve(process.cwd(),'.runtime/assets/brand',process.env.FPL_HOT_DEV_ID+'-mark.png');
  const iconPath=existsSync(brandIcon)?brandIcon:resolve(process.cwd(),'src/icon.png');
  const icon=nativeImage.createFromPath(iconPath);
  if(icon.isEmpty())throw Error('无法读取应用图标：'+iconPath);
  if(process.platform==='darwin')app.dock.setIcon(icon);
  async function openWindow(){
    window=new BrowserWindow({title:app.name,icon,width:1440,height:960,minWidth:760,minHeight:540,webPreferences:{nodeIntegration:false,contextIsolation:true,sandbox:true}});
    if(process.env.FPL_HOT_DEV_ID==='visual-workshop')window.webContents.setUserAgent(window.webContents.getUserAgent()+' FPLDesktop/visual-workshop');
    configureDesktopPermissions(window.webContents.session, origin);
    await installDesktopSession({session:window.webContents.session,origin,headers:await launchSession,
      readIdentity:async cookie=>{
        const response=await fetch(origin+'/v1/auth/me',{headers:{Cookie:cookie},signal:AbortSignal.timeout(5000)});
        if(response.status===401)return null;
        if(!response.ok)throw Error('无法核对开发窗口账号，未替换登录');
        return (await response.json()).user.id;
      },
    });
    window.webContents.on('will-navigate',(event,url)=>{if(new URL(url).origin!==origin)event.preventDefault();});
    window.webContents.setWindowOpenHandler(({url})=>{
      const parsed=new URL(url);
      if(parsed.origin===origin)void window.loadURL(url);
      else if(parsed.protocol==='https:')void shell.openExternal(url);
      return {action:'deny'};
    });
    window.webContents.on('will-prevent-unload',event=>{
      if(dialog.showMessageBoxSync(window,{type:'question',message:'有未保存的更改',buttons:['继续编辑','放弃更改'],defaultId:0,cancelId:0})===1)event.preventDefault();
    });
    await window.loadURL(process.env.FPL_HOT_DEV_URL);
  }
  Menu.setApplicationMenu(Menu.buildFromTemplate([{label:app.name,submenu:[{role:'quit'}]},{role:'editMenu'},{role:'viewMenu'},{role:'windowMenu'}]));
  await openWindow();
  if(process.env.FPL_HOT_DEV_ID==='visual-workshop'){
    const stop=startDesktopInteractions({getWindow:()=>window,backend:process.env.FPL_HOT_DEV_BACKEND,secret:process.env.FPL_HOT_DEV_CONTROL});
    app.on('before-quit',stop);
  }
  app.on('activate',()=>{if(BrowserWindow.getAllWindows().length===0)void openWindow();});
  app.on('window-all-closed',()=>app.quit());
  }).catch(error=>{console.error(error);app.exit(1);});
}
