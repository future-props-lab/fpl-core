/** Download only publisher-pinned payloads; renderer input never supplies a path or command. */
import { createHash } from 'node:crypto';
import { mkdir, open, readFile, rename, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { z } from 'zod';
import { serviceManifestSchema, installationLock, privateJson, SetupError } from './runtime-files.js';

const entrySchema = z.object({
  id: z.literal('dsh-thought-workshop'), name: z.string().min(1),
  manifest_url: z.string().url(), manifest_sha256: z.string().regex(/^[a-f0-9]{64}$/),
}).strict();
export const applicationCatalogSchema = z.object({protocol:z.literal(1), applications:z.array(entrySchema).max(1)}).strict();
export type CatalogEntry = z.infer<typeof entrySchema>;
const digest = (bytes: Uint8Array) => createHash('sha256').update(bytes).digest('hex');
export function downloadUrl(raw: string, allowLoopback = false) {
  const url = new URL(raw);
  if (url.username || url.password || url.hash || (url.protocol !== 'https:' &&
      !(allowLoopback && url.protocol === 'http:' && url.hostname === '127.0.0.1')))
    throw new SetupError('download_origin', '应用源必须为 HTTPS；隔离测试可显式允许回环地址');
  return url;
}
async function download(url: URL, limit: number, signal: AbortSignal) {
  const response = await fetch(url, {redirect:'error', signal:AbortSignal.any([signal, AbortSignal.timeout(120000)])});
  if (!response.ok || !response.body) throw new SetupError('download_failed', '应用下载失败，请检查网络后重试');
  const chunks: Uint8Array[] = []; let size = 0;
  for await (const chunk of response.body) {
    size += chunk.byteLength;
    if (size > limit) throw new SetupError('download_size', '应用下载超过声明大小');
    chunks.push(chunk);
  }
  return Buffer.concat(chunks);
}
export async function cacheApplication(root: string, entry: CatalogEntry, signal: AbortSignal,
                                       allowLoopback = false) {
  const manifestUrl = downloadUrl(entry.manifest_url, allowLoopback);
  const bytes = await download(manifestUrl, 2 * 1024 * 1024, signal);
  if (digest(bytes) !== entry.manifest_sha256) throw new SetupError('manifest_digest', '应用发布清单摘要不匹配');
  const manifest = serviceManifestSchema.parse(JSON.parse(bytes.toString('utf8')));
  if (manifest.id !== entry.id) throw new SetupError('application_mismatch', '下载包不属于所选应用');
  const payloadUrl = downloadUrl(new URL(manifest.payload, manifestUrl).href, allowLoopback);
  if (payloadUrl.origin !== manifestUrl.origin) throw new SetupError('download_origin', '应用包必须与发布清单同源');
  const release = await installationLock(root, entry.id + '-download');
  const target = join(root, 'downloads', entry.id, manifest.sha256), preparing = target + '.preparing';
  try {
    try {
      const cached = await readFile(join(target, 'service.zip'));
      if (cached.length === manifest.byte_size && digest(cached) === manifest.sha256) {
        await privateJson(join(target, 'service.json'), manifest);
        return {manifest, url:pathToFileURL(join(target, 'service.json'))};
      }
    } catch (error:any) { if(error.code !== 'ENOENT') throw error; }
    await rm(preparing, {recursive:true,force:true});
    await mkdir(preparing, {recursive:true,mode:0o700});
    const payload = await download(payloadUrl, manifest.byte_size, signal);
    if (payload.length !== manifest.byte_size || digest(payload) !== manifest.sha256)
      throw new SetupError('payload_digest', '应用包大小或摘要不匹配');
    const file = await open(join(preparing,'service.zip'),'wx',0o600);
    try { await file.writeFile(payload); } finally { await file.close(); }
    await privateJson(join(preparing,'service.json'), manifest);
    signal.throwIfAborted();
    await rm(target,{recursive:true,force:true});
    await rename(preparing,target);
    return {manifest,url:pathToFileURL(join(target,'service.json'))};
  } finally { await rm(preparing,{recursive:true,force:true}); await release(); }
}
