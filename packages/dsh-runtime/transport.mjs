/** Shared bounded HTTP transfer. Applications inject credential and resource capabilities. */
import { createHash, randomUUID } from "node:crypto";
import { createReadStream, openAsBlob } from "node:fs";
import { readFile, lstat, mkdir, mkdtemp, open, rm } from "node:fs/promises";
import { join } from "node:path";
import { homedir } from "node:os";
const LIMIT = 256 * 1024 * 1024;
const failure = (code, message) => Object.assign(new Error(message), { code });

/**
 * ports supplies credentialLocation, optional localServiceConfiguration, resourceChunk,
 * importResourceStream/importResource and optional fetch. No DSH Context is retained.
 * The application owns its identity and operation contract; resources stay provider-owned.
 */
export async function applicationRequest(ports, config, endpoint, applicationId, operation, arguments_, context) {
  if (!/^[a-z][a-z0-9-]*$/.test(applicationId)) throw failure("FPL_APPLICATION_ID", "应用标识无效。");
  const managed = !config.credentialFile && await ports.localServiceConfiguration?.("dsh-" + applicationId);
  let credentialFile;
  try {
    credentialFile = managed?.credentialFile || await ports.credentialLocation(config.credentialFile, "dsh-" + applicationId, config.serviceDirectory);
    const stat = await lstat(credentialFile);
    if (!stat.isFile() || stat.isSymbolicLink() || stat.mode & 0o077)
      throw new Error("应用凭据文件必须仅所有者可读。");
  } catch (error) {
    if (error.code === "ENOENT" || error.code === "FPL_SETUP_REQUIRED") throw failure("FPL_SETUP_REQUIRED", "请先在 FPL 安装与连接设置中安装并授权此工坊。");
    throw error;
  }
  const options = JSON.parse(await readFile(credentialFile, "utf8"));
  if (options.endpoint !== endpoint.origin || typeof options.token !== "string") throw new Error("应用凭据与服务地址不匹配。");
  const path = operation.path.replace(/\{([^}]+)\}/g, (_match, key) => {
    const value = arguments_.path?.[key];
    if (typeof value !== "string" || !value || value === "." || value === "..") throw failure("FPL_INVALID_ARGS", "缺少或无效路径参数：" + key);
    return encodeURIComponent(value);
  });
  const url = new URL(path, endpoint);
  if (url.origin !== endpoint.origin || url.username || url.password)
    throw failure("FPL_OPERATION_ORIGIN", "操作地址不属于当前应用。");
  for (const [key, value] of Object.entries(arguments_.query || {}).filter(([, value]) => value != null))
    for (const part of Array.isArray(value) ? value : [value]) url.searchParams.append(key, String(part));
  const signal = AbortSignal.any([context.signal, AbortSignal.timeout(300000)]);
  const headers = { Authorization: "Bearer " + options.token };
  let temporary;
  const temp = async () => {
    if (!temporary) {
      const base = process.env.DSH_FPL_TRANSFER_ROOT || join(homedir(), "Library/Application Support/DSH-FPL-Runtime/.runtime/transfers");
      await mkdir(base, { recursive: true, mode: 0o700 });
      temporary = await mkdtemp(join(base, applicationId + "-"));
    }
    return temporary;
  };
  try {
    let body, aggregate = 0;
    if (Object.keys(arguments_.files || {}).length) {
      body = new FormData();
      for (const [key, value] of Object.entries(arguments_.body || {})) if (value != null) body.append(key, String(value));
      for (const [field, identity] of Object.entries(arguments_.files)) {
        let offset = 0, metadata, digest;
        const hash = createHash("sha256"), file = join(await temp(), "input-" + randomUUID());
        const output = await open(file, "wx", 0o600);
        try {
          while (true) {
            signal.throwIfAborted();
            const chunk = await ports.resourceChunk(identity, offset, signal);
            if (chunk.offset !== offset || !Number.isSafeInteger(chunk.byte_size) || chunk.byte_size > LIMIT || chunk.byte_size < 0)
              throw failure("FPL_RESOURCE_RECEIPT", "Core 资源回执无效或文件过大。");
            const data = Buffer.from(chunk.data_base64, "base64");
            if (chunk.next_offset !== offset + data.length || (!data.length && !chunk.eof) || chunk.next_offset > chunk.byte_size)
              throw failure("FPL_RESOURCE_RECEIPT", "Core 资源分块不完整。");
            if (digest && digest !== chunk.sha256) throw failure("FPL_RESOURCE_DIGEST", "Core 资源校验和已改变。");
            aggregate += data.length;
            if (aggregate > LIMIT) throw failure("FPL_RESOURCE_LIMIT", "本次素材总大小超过 256 MiB。");
            digest = chunk.sha256; hash.update(data); await output.writeFile(data);
            offset = chunk.next_offset; metadata = chunk;
            if (chunk.eof) break;
          }
        } finally { await output.close(); }
        if (offset !== metadata.byte_size || hash.digest("hex") !== digest) throw failure("FPL_RESOURCE_DIGEST", "Core 资源长度或摘要不符。");
        body.append(field, await openAsBlob(file, { type: metadata.mime_type }), metadata.name);
      }
    } else if (arguments_.body !== undefined) {
      headers["Content-Type"] = "application/json"; body = JSON.stringify(arguments_.body);
    }
    const response = await (ports.fetch || fetch)(url, { method: operation.method, headers, body, signal, redirect: "error" });
    if (!response.ok) {
      let error;
      try { error = await response.json(); } catch {}
      const detail = error?.detail;
      throw failure(error?.code || detail?.code || "FPL_HTTP_" + response.status,
        error?.message || error?.title || (typeof detail === "string" ? detail : detail?.message) || "应用请求失败：" + response.status);
    }
    if (response.status === 204) return { ok: true };
    if (response.headers.get("content-type")?.includes("application/json") && !/attachment|filename=/i.test(response.headers.get("content-disposition") || "")) return await response.json();
    const file = join(await temp(), "output"), output = await open(file, "wx", 0o600), hash = createHash("sha256");
    let total = 0;
    try {
      for await (const chunk of response.body) {
        signal.throwIfAborted(); total += chunk.byteLength;
        if (total > LIMIT) throw failure("FPL_RESOURCE_LIMIT", "应用导出超过 Core 资源上限，请从应用界面下载。");
        hash.update(chunk); await output.writeFile(chunk);
      }
    } finally { await output.close(); }
    const mime = (response.headers.get("content-type") || "application/octet-stream").split(";")[0];
    const extension = { "application/json": "json", "text/html": "html", "application/x-subrip": "srt", "application/zip": "zip", "video/mp4": "mp4", "image/png": "png", "application/pdf": "pdf", "audio/wav": "wav", "text/plain": "txt", "text/markdown": "md", "application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx" }[mime] || "bin";
    const metadata = { application_id: applicationId, name: applicationId + "-export." + extension, mime_type: mime };
    let resource;
    if (ports.importResourceStream) {
      resource = await ports.importResourceStream(createReadStream(file, { highWaterMark: 256 * 1024 }), { ...metadata, byte_size: total, sha256: hash.digest("hex") }, signal);
    } else {
      // Compatibility with older Core bridges is bounded; large media needs the streaming API.
      if (total > 8 * 1024 * 1024) throw failure("FPL_CORE_UPDATE_REQUIRED", "大文件导出需要更新 Core 连接器。");
      resource = await ports.importResource(await readFile(file), metadata, signal);
    }
    return { resource };
  } finally { if (temporary) await rm(temporary, { recursive: true, force: true }); }
}
