/** Program preparation and explicit provider setup; never reads a provider's business files. */
import { lstat, mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import {
  formalDirectory,
  privateJson,
  readPrivateJson,
  SetupError,
} from "./runtime-files.js";
import { runProgram } from "./runtime-bootstrap.js";
import {
  NativeGoService,
  nativeProviderEnvironment,
  type NativeGoOptions,
} from "./native-go-service.js";
import {
  nativeServiceManifestSchema,
  type NativeServiceManifest,
} from "./native-service-manifest.js";
import { verifyNativeProgram, prepareNativeProgram } from "./native-program.js";
import {
  nativeDiagnosticRoot,
  recordNativeInstallFailure,
} from "./native-install-diagnostics.js";
export { verifyNativeProgram } from "./native-program.js";
export type NativeInstallation = {
  runtime: "go";
  dataRoot: string;
  manifest: NativeServiceManifest;
  instance?: string;
  /** Legacy persisted field; new launches use only manifest-declared payload tools. */
  toolDirectory?: string;
};
export function nativeStateRoot(base: string, id: string) {
  return join(
    formalDirectory(base),
    "native-go",
    id === "core" ? "core" : join("workshops", id),
  );
}
export function nativeLaunch(
  directory: string,
  native: NativeInstallation,
): NativeGoOptions {
  const manifest = nativeServiceManifestSchema.parse(native.manifest);
  const environment: NonNullable<NativeGoOptions["environment"]> = {};
  for (const engine of manifest.engines) {
    const prefix =
      engine.kind === "video"
        ? "FPL_VIDEO_ENGINE"
        : engine.kind === "presentation"
          ? "FPL_PRESENTATION_ENGINE"
          : engine.kind === "media"
            ? "FPL_MEDIA_ENGINE"
            : "FPL_AGENT_ENGINE";
    environment[`${prefix}_PYTHON`] = join(
      directory,
      engine.directory,
      ".venv/bin/python",
    );
    environment[`${prefix}_SCRIPT`] = join(
      directory,
      engine.directory,
      engine.script,
    );
    if (engine.kind === "video" && engine.export_script)
      environment.FPL_VIDEO_EXPORT_ENGINE_SCRIPT = join(
        directory,
        engine.directory,
        engine.export_script,
      );
    if (engine.kind === "video" && engine.media_script)
      environment.FPL_VIDEO_MEDIA_ENGINE_SCRIPT = join(
        directory,
        engine.directory,
        engine.media_script,
      );
  }
  if (manifest.media) {
    const key =
      manifest.id === "core"
        ? "FPL_AGENT_ENGINE_TOOL_DIRECTORY"
        : manifest.id === "dsh-video-editor"
          ? "FPL_VIDEO_ENGINE_TOOL_DIRECTORY"
          : "FPL_MEDIA_ENGINE_TOOL_DIRECTORY";
    environment[key] = join(directory, manifest.media.directory);
  }
  return {
    executable: join(directory, manifest.executable),
    dataRoot: formalDirectory(native.dataRoot),
    webRoot: join(directory, manifest.web_root),
    instance: native.instance,
    environment,
  };
}
export async function nativeSetup(
  directory: string,
  native: NativeInstallation,
  action: "init" | "connect-core" | "bootstrap-link",
  extra: string[] = [],
  signal?: AbortSignal,
) {
  const diagnosticRoot = nativeDiagnosticRoot(directory, native.manifest);
  try {
    await verifyNativeProgram(directory, native.manifest);
  } catch (error) {
    await recordNativeInstallFailure(
      diagnosticRoot,
      directory,
      native.manifest,
      "provider-verify",
      error,
      !!signal?.aborted,
    );
    throw error;
  }
  let options: NativeGoOptions;
  try {
    options = nativeLaunch(directory, native);
    // Provider initialization publishes the root atomically; the Host prepares
    // only its parent, leaving the business root absent until provider approval.
    if (action === "init" || action === "connect-core")
      await mkdir(dirname(options.dataRoot), { recursive: true, mode: 0o700 });
  } catch (error) {
    await recordNativeInstallFailure(
      diagnosticRoot,
      directory,
      native.manifest,
      `provider-${action}`,
      error,
      !!signal?.aborted,
    );
    throw error;
  }
  try {
    return await runProgram(
      options.executable,
      [action, "--data-root", options.dataRoot, ...extra],
      directory,
      signal,
      nativeProviderEnvironment(options.environment),
    );
  } catch (error) {
    await recordNativeInstallFailure(
      diagnosticRoot,
      directory,
      native.manifest,
      `provider-${action}`,
      error,
      !!signal?.aborted,
    );
    // Never reflect provider output containing one-time proofs or installation credentials.
    throw new SetupError(
      "native_setup_unconfirmed",
      "提供方尚未确认安装步骤完成；原数据保留，请核对后重试。",
    );
  }
}
/** Only an explicit install can initialize Core. An interrupted init is inspected, never replayed. */
export async function initializeNativeCore(
  root: string,
  directory: string,
  native: NativeInstallation,
  endpoint: string,
  signal: AbortSignal,
) {
  const journal = join(root, "operations", "native-core-init.json");
  let existing = false;
  try {
    await lstat(native.dataRoot);
    existing = true;
  } catch (error: any) {
    if (error.code !== "ENOENT") throw error;
  }
  if (existing) {
    const intent = await readPrivateJson(journal).catch(() => null);
    if (!intent || intent.dataRoot !== native.dataRoot)
      throw new SetupError(
        "native_existing_root",
        "已有 Go 数据根未由本安装登记；请通过提供方显式迁移或恢复。",
      );
  } else {
    await privateJson(journal, {
      version: 1,
      dataRoot: native.dataRoot,
      phase: "initializing",
    });
    await nativeSetup(directory, native, "init", [], signal);
  }
  const state = await new NativeGoService(
    "core",
    endpoint,
    nativeLaunch(directory, native),
  ).command("status");
  return { ...native, instance: state.instance };
}

export type NativeProgramRecord = {
  directory: string;
  sha256: string;
  version: string;
  account?: string;
  native?: NativeInstallation;
};
type InstallHost = {
  root: string;
  source: URL;
  base: string;
  manifest: NativeServiceManifest;
  endpoint: string;
  previous?: NativeProgramRecord;
  signal: AbortSignal;
  step(value: string): void;
  stop(): Promise<void>;
  start(): Promise<void>;
  save(record: NativeProgramRecord): Promise<void>;
};
/** New applications remain program-only until their own provider verifies a browser grant. */
export async function installNativeManaged(host: InstallHost) {
  const { root, manifest, previous, signal } = host;
  if (previous && !previous.native)
    throw new SetupError(
      "native_migration_required",
      "已有 Python 安装需要显式迁入；不会切换为空 Go 数据库。",
    );
  const directory = join(root, "services", manifest.id, manifest.sha256);
  let wasRunning = false,
    stopped = false,
    published = false;
  const native: NativeInstallation = {
    runtime: "go",
    dataRoot: nativeStateRoot(host.base, manifest.id),
    manifest,
    instance: previous?.native?.instance,
  };
  try {
    if (previous?.native && (manifest.id === "core" || previous.account)) {
      const prior = await new NativeGoService(
        manifest.id,
        host.endpoint,
        nativeLaunch(previous.directory, previous.native),
      ).command("status");
      wasRunning = prior.running;
      host.step("等待提供方保存并停止原实例");
      await host.stop();
      stopped = true;
    }
    host.step("校验独立 Go 程序与页面");
    await mkdir(dirname(directory), { recursive: true, mode: 0o700 });
    await prepareNativeProgram(
      root,
      host.source,
      directory,
      manifest,
      signal,
      host.step,
    );
    signal.throwIfAborted();
    if (manifest.id === "core") {
      if (previous?.native) {
        const state = await new NativeGoService(
          "core",
          host.endpoint,
          nativeLaunch(directory, native),
        ).command("status");
        native.instance = state.instance;
      } else
        Object.assign(
          native,
          await initializeNativeCore(
            root,
            directory,
            native,
            host.endpoint,
            signal,
          ),
        );
    }
    await host.save({
      directory,
      sha256: manifest.sha256,
      version: manifest.version,
      account: previous?.account,
      native,
    });
    published = true;
    if (manifest.id === "core" || wasRunning) {
      await host.start();
      host.step("服务已准备；请在浏览器确认账号与授权");
    } else
      host.step(
        previous?.account
          ? "程序已准备，首次业务请求按需启动"
          : "程序已准备，请在 Core 批准服务连接；DSH随后单独授权",
      );
  } catch (error) {
    if (previous && published) await host.save(previous);
    if (previous && stopped && wasRunning) await host.start().catch(() => {});
    // A fresh initialized root is retained even when start is unconfirmed. Never erase business state.
    throw error;
  }
}
