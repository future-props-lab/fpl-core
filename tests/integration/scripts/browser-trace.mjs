import { join } from "node:path";
/** Strip browser credentials from a local Playwright trace before attaching evidence. */
import { mkdtemp, readFile, rename, rm, writeFile } from "node:fs/promises";
import { coreRequire } from "./browser-dependencies.mjs";
const { unzipSync, zipSync } = coreRequire("fflate");
const sensitive =
  /^(?:password|confirmation|token|csrf|ticket|code|verifier|bootstrap_token|access_token|refresh_token|client_secret|api_key|secret_key|secret)$/i;
export async function redactBrowserTrace(path, known = []) {
  const files = unzipSync(await readFile(path)),
    secrets = new Set(
      known.filter((v) => typeof v === "string" && v.length >= 8),
    );
  const add = (value) => {
    if (typeof value === "string" && value.length >= 8) secrets.add(value);
  };
  const urlSecrets = (value) => {
    try {
      const u = new URL(value);
      for (const part of [u.search, u.hash.slice(1)])
        for (const [key, value] of new URLSearchParams(part))
          if (sensitive.test(key)) add(value);
    } catch {}
  };
  const walk = (value) => {
    if (!value || typeof value !== "object") return;
    if (typeof value.name === "string" && typeof value.value === "string") {
      if (/^(?:cookie|set-cookie)$/i.test(value.name))
        for (const part of value.value.split(";")) {
          const [key, ...tail] = part.trim().split("=");
          if (
            !/^(?:path|domain|expires|max-age|samesite|secure|httponly)$/i.test(
              key,
            )
          )
            add(tail.join("="));
        }
      if (/^(?:authorization|x-api-key|api-key)$/i.test(value.name)) {
        add(value.value);
        add(value.value.replace(/^Bearer\s+/i, ""));
      }
      if (/(?:^|_)(?:session|csrf|token)$/i.test(value.name)) add(value.value);
      if (/csrf/i.test(value.name)) add(value.value);
      if (/^location$/i.test(value.name)) urlSecrets(value.value);
    }
    for (const [key, child] of Object.entries(value)) {
      if (sensitive.test(key)) add(child);
      if (key === "cookies" && Array.isArray(child))
        for (const cookie of child) add(cookie?.value);
      if (key === "url" && typeof child === "string") urlSecrets(child);
      if (key === "text" && typeof child === "string")
        try {
          walk(JSON.parse(child));
        } catch {}
      walk(child);
    }
  };
  const textFiles = new Map();
  for (const [name, bytes] of Object.entries(files)) {
    try {
      const value = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
      textFiles.set(name, value);
      for (const line of value.split("\n"))
        try {
          walk(JSON.parse(line));
        } catch {}
    } catch {
      /* Images and binary attachments retain their original bytes. */
    }
  }
  const replacements = [...secrets]
    .flatMap((v) => [v, JSON.stringify(v).slice(1, -1), encodeURIComponent(v)])
    .filter(Boolean)
    .sort((a, b) => b.length - a.length);
  for (const [name, value] of textFiles) {
    let clean = value;
    for (const secret of replacements)
      clean = clean.replaceAll(secret, "[redacted]");
    files[name] = new TextEncoder().encode(clean);
  }
  await writeFile(path, zipSync(files, { level: 6 }), { mode: 0o600 });
}

// Only publish the sanitized archive. Failed stops or malformed traces cannot
// leave unredacted data (or evidence from a previous attempt) at trace.zip.
export async function saveBrowserTrace(context, output, known) {
  const target = join(output, "trace.zip");
  await rm(target, { force: true });
  const staging = await mkdtemp(join(output, ".private-trace-"));
  const path = join(staging, "trace.zip");
  try {
    await context.tracing.stop({ path });
    await redactBrowserTrace(path, known);
    await rename(path, target);
  } finally {
    await rm(staging, { recursive: true, force: true });
  }
}
