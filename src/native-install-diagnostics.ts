/** Private, bounded diagnostic projections; arbitrary provider output is never persisted. */
import { constants } from "node:fs";
import { lstat, mkdir, open, realpath } from "node:fs/promises";
import { basename, dirname, join } from "node:path";
import { formalDirectory, privateJson, sha256 } from "./runtime-files.js";
import type { NativeServiceManifest } from "./native-service-manifest.js";

const steps = {
  "program-prepare": "校验独立 Go 程序与页面",
  "uv-prepare": "准备固定版本 uv",
  "engine-python": "准备固定版本专业引擎 Python",
  "engine-sync": "按锁文件准备专业引擎依赖",
  "engine-verify": "校验专业引擎解释器与程序",
  "program-cleanup": "清理未激活程序暂存目录",
  "provider-verify": "校验提供方程序",
  "provider-init": "初始化全新 Core 数据根",
  "provider-connect-core": "由提供方核验浏览器授权连接",
  "provider-bootstrap-link": "读取首管理员引导入口",
} as const;
export type NativeInstallPhase = keyof typeof steps;
const safeCodes = new Set([
  "EACCES",
  "EPERM",
  "ENOENT",
  "ENOSPC",
  "EROFS",
  "EIO",
  "ETIMEDOUT",
  "ECONNREFUSED",
  "ECONNRESET",
  "EHOSTUNREACH",
  "EPIPE",
  "EEXIST",
  "ENOTDIR",
  "EISDIR",
  "ELOOP",
  "ABORT_ERR",
  "native_program_path",
  "native_program_changed",
  "payload_size",
  "payload_digest",
  "payload_manifest",
  "payload_path",
  "uv_unusable",
  "uv_download",
  "uv_digest",
  "program_timeout",
  "program_output",
  "unsupported_platform",
]);
const services = new Set([
  "core",
  "dsh-visual-workshop",
  "dsh-video-editor",
  "dsh-presentation-workshop",
  "dsh-thought-workshop",
]);
const maximumLogBytes = 4096;

export function nativeDiagnosticRoot(
  directory: string,
  manifest: NativeServiceManifest,
) {
  if (
    basename(directory) !== manifest.sha256 ||
    basename(dirname(directory)) !== manifest.id ||
    basename(dirname(dirname(directory))) !== "services"
  )
    return undefined;
  return dirname(dirname(dirname(directory)));
}

async function directory(path: string) {
  const info = await lstat(path);
  if (
    !info.isDirectory() ||
    info.isSymbolicLink() ||
    (await realpath(path)) !== path
  )
    throw new Error("Unverified diagnostic directory");
}

async function dependency(error: unknown, path: string, digest: string) {
  const stderr = (error as { stderr?: unknown } | null)?.stderr;
  if (typeof stderr !== "string") return undefined;
  const bounded = stderr.slice(0, 8192);
  const missing =
    /(?:^|\n)error: Failed to download `([a-z0-9][a-z0-9._-]{0,99})==([0-9][a-zA-Z0-9.!+-]{0,79})`(?:\r?\n|$)/.exec(
      bounded,
    );
  if (!missing || !/^[a-f0-9]{64}$/.test(digest)) return undefined;
  const file = await open(path, constants.O_RDONLY | constants.O_NOFOLLOW);
  try {
    const info = await file.stat();
    if (
      !info.isFile() ||
      info.size > 2 * 1024 * 1024 ||
      (await realpath(path)) !== path
    )
      return undefined;
    const buffer = Buffer.alloc(2 * 1024 * 1024 + 1);
    const { bytesRead } = await file.read(buffer, 0, buffer.length, 0);
    if (
      bytesRead !== info.size ||
      sha256(buffer.subarray(0, bytesRead)) !== digest
    )
      return undefined;
    // This is only an allowlist for log projection, never a TOML execution parser.
    const matched = buffer
      .subarray(0, bytesRead)
      .toString("utf8")
      .split(/^\[\[package\]\]\s*$/m)
      .some(
        (block) =>
          /^name = "([^"]+)"\s*$/m.exec(block)?.[1] === missing[1] &&
          /^version = "([^"]+)"\s*$/m.exec(block)?.[1] === missing[2],
      );
    if (!matched) return undefined;
    return {
      name: missing[1],
      version: missing[2],
      hint: bounded.includes("Network connectivity is disabled")
        ? "offline-cache-missing"
        : "dependency-download-unavailable",
    };
  } finally {
    await file.close();
  }
}

/** Logging is best effort and cannot replace the original failure/cancellation. */
export async function recordNativeInstallFailure(
  root: string | undefined,
  program: string,
  manifest: NativeServiceManifest,
  phase: NativeInstallPhase,
  error: unknown,
  cancelled: boolean,
  lock?: { path: string; sha256: string },
) {
  try {
    if (
      !root ||
      !services.has(manifest.id) ||
      !/^[a-f0-9]{64}$/.test(manifest.sha256) ||
      !(phase in steps)
    )
      return;
    root = formalDirectory(root);
    if (program !== join(root, "services", manifest.id, manifest.sha256))
      return;
    for (const path of [
      root,
      join(root, "services"),
      join(root, "services", manifest.id),
    ])
      await directory(path);
    try {
      await directory(program);
    } catch (problem: any) {
      if (problem.code !== "ENOENT") throw problem;
    }
    const logs = join(root, "logs");
    try {
      await mkdir(logs, { mode: 0o700 });
    } catch (problem: any) {
      if (problem.code !== "EEXIST") throw problem;
    }
    await directory(logs);
    if ((await lstat(logs)).mode & 0o077) return;
    const target = join(logs, manifest.id + "-native-install.log");
    try {
      const info = await lstat(target);
      if (
        !info.isFile() ||
        info.isSymbolicLink() ||
        info.mode & 0o077 ||
        info.size > maximumLogBytes
      )
        return;
      const prior = await open(
        target,
        constants.O_RDONLY | constants.O_NOFOLLOW,
      );
      try {
        const value = JSON.parse(await prior.readFile("utf8"));
        if (
          value.schema_version !== 1 ||
          value.service !== manifest.id ||
          value.kind !== "native-install-diagnostic"
        )
          return;
      } finally {
        await prior.close();
      }
    } catch (problem: any) {
      if (problem.code !== "ENOENT") throw problem;
    }
    const candidate = (error as { code?: unknown } | null)?.code;
    const exitCode =
      typeof candidate === "number" &&
      Number.isInteger(candidate) &&
      candidate >= 0 &&
      candidate <= 255
        ? candidate
        : undefined;
    const code =
      typeof candidate === "string" && safeCodes.has(candidate)
        ? candidate
        : cancelled
          ? "cancelled"
          : exitCode === undefined
            ? "native_install_failed"
            : "program_failed";
    let missing;
    if (
      phase === "engine-sync" &&
      lock &&
      lock.path ===
        join(
          program,
          "engines",
          manifest.id === "core" ? "agent" : "video",
          "uv.lock",
        )
    ) {
      missing = await dependency(error, lock.path, lock.sha256).catch(
        () => undefined,
      );
    }
    const value = {
      schema_version: 1,
      kind: "native-install-diagnostic",
      service: manifest.id,
      phase,
      step: steps[phase],
      status: cancelled ? "cancelled" : "failed",
      code,
      exit_code: exitCode,
      dependency: missing,
      provider_output: "[redacted]",
    };
    if (
      Buffer.byteLength(JSON.stringify(value) + "\n", "utf8") > maximumLogBytes
    )
      return;
    await privateJson(target, value);
  } catch {
    /* Keep the original error even when diagnostic storage is unavailable. */
  }
}
