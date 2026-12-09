/** Authenticated local handoff; the provider's OS lock remains the final authority. */
import {createServer} from 'node:http';
import {randomBytes, timingSafeEqual} from 'node:crypto';
import {open, readFile, unlink, lstat} from 'node:fs/promises';
import {join} from 'node:path';

const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
function alive(pid) {
  if (!Number.isInteger(pid) || pid < 1) throw Error('运行记录 PID 无效');
  try { process.kill(pid, 0); return true; }
  catch (error) { if (error.code === 'ESRCH') return false; throw error; }
}
function equal(a, b) {
  const left = Buffer.from(a || ''), right = Buffer.from(b);
  return left.length === right.length && timingSafeEqual(left, right);
}

export async function claimDesktopState(root, {mode, onSwitch, onWait = () => {}, timeout = 300000, controlTimeout = 5000, retryDelay = 500}) {
  const path = join(root, '.desktop-runtime.json');
  const deadline = Date.now() + timeout;
  let file;
  while (!file) {
    try { file = await open(path, 'wx', 0o600); }
    catch (error) {
      if (error.code !== 'EEXIST') throw error;
      try {
        const info = await lstat(path);
        if (!info.isFile() || info.isSymbolicLink() || (info.mode & 0o077)) throw Error('运行记录权限不安全');
        const raw = await readFile(path, 'utf8');
        let previous;
        try { previous = JSON.parse(raw); }
        catch { if (Date.now() - info.mtimeMs < 5000) { await delay(100); continue; } throw Error('运行记录不完整，请核对进程后恢复'); }
        if (!alive(previous.pid)) {
          // Do not unlink a successor's record after a concurrent handoff.
          if (await readFile(path, 'utf8') === raw) await unlink(path);
          continue;
        }
        if (!Number.isInteger(previous.port) || previous.port < 1024 || previous.port > 65535 || typeof previous.token !== 'string') throw Error('运行记录无效');
        let response;
        try {
          response = await fetch(`http://127.0.0.1:${previous.port}/switch`, {
            method:'POST', headers:{'x-fpl-runtime':previous.token}, signal:AbortSignal.timeout(controlTimeout),
          });
        } catch (error) {
          // A public switch can outlive one HTTP request while the old backend
          // drains. Re-observe its lease; never delete an alive owner's record.
          if ((error.name === 'TimeoutError' || error.name === 'AbortError' || error instanceof TypeError) && Date.now() < deadline) {
            onWait('waiting-for-public-release');
            await delay(retryDelay); continue;
          }
          throw error;
        }
        if (!response.ok) throw Error('运行实例身份校验失败');
        const result = await response.json();
        onWait(result.state);
        if (result.state === 'dirty') throw Error('另一个窗口有未保存内容，请保存后重新切换。');
        if (Date.now() >= deadline) throw Error('原实例仍忙，请等待任务完成后重新切换。');
        await delay(500);
      } catch (error) {
        if (error.code === 'ENOENT') continue;
        // Other failures retain the current owner and its state.
        throw error;
      }
    }
  }
  const token = randomBytes(32).toString('hex');
  let ready = false, switching = false;
  const server = createServer(async (req, res) => {
    if (req.headers.origin || !equal(req.headers['x-fpl-runtime'], token) || req.headers.host !== `127.0.0.1:${server.address().port}`) {
      res.writeHead(403); res.end(); return;
    }
    if (req.method !== 'POST' || req.url !== '/switch') { res.writeHead(404); res.end(); return; }
    let result = {state:'starting'};
    if (ready && !switching) {
      switching = true;
      try { result = await onSwitch(); }
      catch { result = {state:'unavailable'}; }
      finally { switching = false; }
    }
    res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(result));
  });
  try {
    await new Promise((ok, fail) => { server.once('error', fail); server.listen(0, '127.0.0.1', ok); });
    await file.writeFile(JSON.stringify({version:1, pid:process.pid, port:server.address().port, token, mode}));
    await file.close();
  } catch (error) {
    await file.close().catch(() => {}); server.close(); await unlink(path); throw error;
  }
  let released = false;
  return {
    ready() { ready = true; },
    async release() {
      if (released) return;
      released = true; ready = false;
      await new Promise(resolve => server.close(resolve));
      const current = JSON.parse(await readFile(path, 'utf8'));
      if (current.token === token) await unlink(path);
    },
  };
}

export async function backendIdle(origin, secret) {
  const response = await fetch(origin + '/__desktop/status', {headers:{'x-fpl-control':secret}, signal:AbortSignal.timeout(3000)});
  if (!response.ok) throw Error('后端状态检查失败，未停止实例');
  return (await response.json()).active_tasks === 0;
}

export async function stopBackend(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  child.kill('SIGTERM');
  for (let i = 0; i < 1800; i++) {
    if (child.exitCode !== null || child.signalCode !== null) return;
    await delay(100);
  }
  throw Error('后端未正常退出；未强制结束，也未释放数据目录。');
}
