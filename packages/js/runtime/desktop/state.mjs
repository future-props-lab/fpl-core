/** The desktop and source launcher share one product-owned business directory. */
import {homedir} from 'node:os';
import {join, resolve} from 'node:path';
import {readFile, realpath, stat} from 'node:fs/promises';

export function desktopStateRoot(applicationId, {appData = join(homedir(), 'Library/Application Support'), env = process.env} = {}) {
  if (!/^dsh-[a-z0-9]+(?:-[a-z0-9]+)*$/.test(applicationId)) throw Error('无效的工坊 ID');
  return resolve(env.FPL_DESKTOP_STATE_ROOT || join(appData, 'FPL', applicationId));
}

export async function existingDesktopState(applicationId, options) {
  const root = desktopStateRoot(applicationId, options);
  try {
    if (!(await stat(root)).isDirectory()) throw Error('not a directory');
    const owner = JSON.parse(await readFile(join(root, 'go-owner.json'), 'utf8'));
    const identity = JSON.parse(await readFile(join(root, 'identity.json'), 'utf8'));
    if (owner.schema_version !== 1 || owner.runtime !== 'go' || owner.embedded_core !== true || owner.application_id !== applicationId || identity.id !== applicationId) throw Error('identity mismatch');
    await stat(join(root, 'core/identity/identity.db'));
    return await realpath(root);
  } catch (error) {
    throw Error(`正式数据不可用或身份不匹配：${root}；未创建空库。`, {cause:error});
  }
}
