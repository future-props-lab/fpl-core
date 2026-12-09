/** Shared desktop lifecycle. Products supply their own executable, arguments and state. */
import { app, BrowserWindow, dialog, nativeImage, session, shell, Menu } from 'electron';
import { spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdir, open, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import {createServer} from 'node:net';
import {existsSync} from 'node:fs';
import {desktopStateRoot, existingDesktopState} from './state.mjs';
import {claimDesktopState, backendIdle, stopBackend} from './lifecycle.mjs';
import {configureDesktopPermissions} from './permissions.mjs';

async function availablePort(preferred) {
  return await new Promise((resolve, reject) => {
    const server = createServer();
    server.once('error', error => {
      if (error.code === 'EADDRINUSE') availablePort(0).then(resolve, reject);
      else reject(error);
    });
    server.listen(preferred, '127.0.0.1', () => {
      const port = server.address().port;
      server.close(error => error ? reject(error) : resolve(port));
    });
  });
}

export async function runDesktop(config) {
  try { await runDesktopImpl(config); }
  catch (error) { console.error("Desktop startup failed:", error); dialog.showErrorBox(config.title, String(error)); app.quit(); }
}

async function runDesktopImpl(config) {
  let window, backend, lease, quitting = false, checkingQuit = false, allowDiscard = false;
  app.on('second-instance', () => { window?.show(); window?.focus(); });
  app.setName(config.title);
  app.setPath('userData', desktopStateRoot(config.applicationId, {appData:app.getPath('appData')}));
  if (!app.requestSingleInstanceLock()) { app.quit(); return; }
  await app.whenReady();
  const icon = config.icon ? nativeImage.createFromPath(config.icon) : undefined;
  if (icon?.isEmpty()) throw new Error('无法读取应用图标：' + config.icon);
  if (icon && process.platform === 'darwin') app.dock.setIcon(icon);
  const root = process.env.FPL_DESKTOP_STATE_ROOT || app.getPath('userData');
  // An explicit root remains available for isolated first-install tests.
  if (!process.env.FPL_DESKTOP_STATE_ROOT || existsSync(join(root,'identity.json'))) await existingDesktopState(config.applicationId, {appData:app.getPath('appData')});
  await mkdir(root, {recursive: true, mode: 0o700});
  let origin;
  const launch = randomBytes(32).toString('hex');
  lease = await claimDesktopState(root, {mode:'desktop', onSwitch:async()=>{
    if (checkingQuit || quitting) return {state:'stopping'};
    if (!await backendIdle(origin, launch)) return {state:'busy'};
    if (window && !window.isDestroyed()) {
      const dirty = await window.webContents.executeJavaScript(`(() => { const e = new Event('beforeunload', {cancelable:true}); window.dispatchEvent(e); return e.defaultPrevented; })()`);
      if (dirty) { window.show(); window.focus(); return {state:'dirty'}; }
    }
    quitting = true;
    // Reply before releasing the control server that owns this request.
    setTimeout(()=>void (async()=>{await stopBackend(backend); await lease.release(); app.quit();})().catch(error=>{quitting=false;dialog.showErrorBox(config.title,String(error));}), 50);
    return {state:'stopping'};
  }});
  let preferred = config.port;
  try {
    const saved = JSON.parse(await readFile(join(root, 'desktop-preferences.json'), 'utf8'));
    if (Number.isInteger(saved.port) && saved.port >= 1024 && saved.port <= 65535) preferred = saved.port;
  } catch (error) { if (error.code !== 'ENOENT') throw error; }
  const port = await availablePort(preferred);
  await writeFile(join(root, 'desktop-preferences.json'), JSON.stringify({version:1,port}), {mode:0o600});
  origin = `http://127.0.0.1:${port}`;
  const log = await open(join(root, 'desktop-backend.log'), 'a', 0o600);
  backend = spawn(config.python, [...config.args, '--state-root', root, '--port', String(port)], {
    cwd: config.cwd, env: {...process.env, ...config.env, FPL_DESKTOP_LAUNCH_SECRET: launch},
    stdio: ['ignore', log.fd, log.fd],
  });
  await log.close();
  let failure;
  backend.on('error', error => { failure = error; });
  backend.on('exit', code => {
    if (!quitting) {
      failure = new Error(`后端已退出（${code}），诊断：${join(root, 'desktop-backend.log')}`);
      dialog.showErrorBox(config.title, failure.message);
      app.quit();
    }
  });
  app.on('before-quit', event => {
    if (quitting || !backend || backend.exitCode !== null) return;
    event.preventDefault();
    if (checkingQuit) return;
    checkingQuit = true;
    void (async () => {
      try {
        const dirty = () => window && !window.isDestroyed() ? window.webContents.executeJavaScript(`(() => {
            const event = new Event('beforeunload', {cancelable: true});
            window.dispatchEvent(event); return event.defaultPrevented;
          })()`) : Promise.resolve(false);
        const waitClean = async (timeout = 10000) => {
          const deadline = Date.now() + timeout;
          while (Date.now() < deadline) {
            if (!await dirty()) return true;
            await new Promise(resolve => setTimeout(resolve, 200));
          }
          return !await dirty();
        };
        if (await dirty()) {
          const choice = await dialog.showMessageBox(window, {
            type: 'question', message: '当前页面有未保存的更改',
            detail: '可以先等待自动保存完成再退出；放弃会丢失本次未保存的修改。',
            buttons: ['保存并退出', '继续编辑', '放弃更改并退出'], defaultId: 0, cancelId: 1,
          });
          if (choice.response === 1) return;
          if (choice.response === 2) allowDiscard = true;
          if (choice.response === 0 && !await waitClean()) {
            const retry = await dialog.showMessageBox(window, {
              type: 'warning', message: '仍有未保存的更改',
              detail: '自动保存没有在等待时间内完成。可以返回继续处理，或明确放弃这些更改。',
              buttons: ['继续编辑', '放弃更改并退出'], defaultId: 0, cancelId: 0,
            });
            if (retry.response === 0) return;
            allowDiscard = true;
          }
        }
        const response = await fetch(origin + '/__desktop/status', {
          headers: {'x-fpl-control': launch}, signal: AbortSignal.timeout(3000),
        });
        if (response.ok && (await response.json()).active_tasks > 0) {
          const choice = await dialog.showMessageBox(window, {
            type: 'question', message: '仍有任务正在执行',
            detail: '退出会停止本机执行。未确认的外部调用会保留回执，重新打开后需要核对结果。',
            buttons: ['继续运行', '退出应用'], defaultId: 0, cancelId: 0,
          });
          if (choice.response === 0) { allowDiscard = false; return; }
        }
        quitting = true;
        await stopBackend(backend);
        await lease.release();
        app.quit();
      } catch (error) {
        dialog.showErrorBox(config.title, '退出检查未完成：' + String(error));
      } finally { checkingQuit = false; }
    })();
  });
  try {
    let ready = false;
    for (let i = 0; i < 150; i++) {
      if (failure) throw failure;
      try {
        const response = await fetch(origin + '/ready', {signal: AbortSignal.timeout(1000)});
        const body = await response.json();
        if (response.ok && body.application === config.applicationId) { ready = true; break; }
      } catch {}
      await new Promise(resolve => setTimeout(resolve, 200));
    }
    if (!ready) throw new Error('启动超时，请查看桌面后端日志。');
    const desktopSession = session.fromPartition(`persist:${config.applicationId}`);
    // Refresh HTTP assets on a new build; cookies, IndexedDB and local storage stay.
    if (config.cacheVersion) {
      const cacheMarker = join(root, 'desktop-cache-version.json');
      let previous;
      try { previous = JSON.parse(await readFile(cacheMarker, 'utf8')).version; }
      catch (error) { if (error.code !== 'ENOENT' && !(error instanceof SyntaxError)) throw error; }
      if (previous !== config.cacheVersion) {
        await desktopSession.clearCache();
        await writeFile(cacheMarker, JSON.stringify({version:config.cacheVersion}), {mode:0o600});
      }
    }
    configureDesktopPermissions(desktopSession, origin);
    const response = await desktopSession.fetch(origin + '/__desktop/session', {
      method: 'POST', headers: {'Origin': origin, 'x-fpl-launch': launch},
    });
    if (!response.ok) throw new Error('无法建立本机会话，端口可能由另一实例占用。');
    const openWindow = async () => {
      window = new BrowserWindow({title: config.title, icon, width: 1440, height: 960,
        minWidth: 760, minHeight: 540, show: false,
        webPreferences: {session: desktopSession, nodeIntegration: false, contextIsolation: true, sandbox: true}});
      window.webContents.on('will-navigate', (event, url) => {
        if (new URL(url).origin !== origin) event.preventDefault();
      });
      window.webContents.setWindowOpenHandler(({url}) => {
        const parsed = new URL(url);
        if (parsed.origin === origin) { window.loadURL(url); }
        else if (parsed.protocol === 'https:') { void shell.openExternal(url); }
        return {action: 'deny'};
      });
      window.webContents.on('will-prevent-unload', event => {
        if (allowDiscard) { event.preventDefault(); return; }
        const choice = dialog.showMessageBoxSync(window, {
          type: 'question', message: '当前页面有未保存的更改',
          buttons: ['继续编辑', '放弃更改'], defaultId: 0, cancelId: 0,
        });
        if (choice === 1) event.preventDefault();
      });
      window.once('ready-to-show', () => window.show());
      await window.loadURL(origin + config.path);
    };
    await openWindow();
    lease.ready();
    const navigate = path => { if (window && !window.isDestroyed()) void window.loadURL(origin+path); };
    Menu.setApplicationMenu(Menu.buildFromTemplate([
      {label:config.title,submenu:[{role:'about'},{type:'separator'},
        {label:'设置…',accelerator:'CmdOrCtrl+,',click:()=>navigate('/core/storage')},
        {label:'账号',click:()=>navigate('/core/account')},
        {label:'旧文件整理',click:()=>navigate('/core/legacy-files')},
        {type:'separator'},{role:'hide'},{role:'hideOthers'},{role:'unhide'},{type:'separator'},{role:'quit'}]},
      {role:'editMenu'},{role:'viewMenu'},{role:'windowMenu'}
    ]));
    app.on('activate', () => { if (BrowserWindow.getAllWindows().length === 0) void openWindow(); });
  } catch (error) {
    dialog.showErrorBox(config.title, String(error));
    app.quit();
  }

}
