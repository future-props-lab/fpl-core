/** Complete one close attempt with at most one discard decision. */
export async function closeWindow({save, stop, resume, confirm, finish}) {
  let failure;
  try { await save(); } catch (error) { failure = error; }
  if (!failure && stop) {
    try { await stop(false); } catch (error) { failure = error; }
  }
  if (failure) {
    if (!await confirm(failure)) {
      await resume();
      return false;
    }
    if (stop) await stop(true);
  }
  finish();
  return true;
}

/** An explicit discard may bypass a shutdown barrier on this provider's PID. */
export async function stopService(service, discard, {kill = process.kill.bind(process), sleep = ms => new Promise(resolve => setTimeout(resolve, ms))} = {}) {
  let status;
  try {
    status = await service('stop', ...(discard ? ['--discard'] : []));
    if (status?.running !== true) return;
    throw Error('服务尚未停止');
  } catch (error) {
    if (!discard) throw error;
    status = await service('status');
    if (status?.running === false) return;
    if (!Number.isInteger(status?.pid) || status.pid < 1) throw error;
  }
  const signal = value => {
    try { kill(status.pid, value); return true; }
    catch (error) { if (error.code === 'ESRCH') return false; throw error; }
  };
  const gone = async () => {
    for (let attempt = 0; attempt < 50; attempt++) {
      if (!signal(0)) return true;
      await sleep(100);
    }
    return false;
  };
  if (!signal('SIGTERM') || await gone()) return;
  signal('SIGKILL');
  if (!await gone()) throw Error('服务进程仍在运行，请查看日志');
}
