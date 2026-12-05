/** Immutable program verification and isolated professional-engine preparation. */
import {
  access,
  lstat,
  mkdir,
  readFile,
  realpath,
  rename,
  rm,
} from "node:fs/promises";
import { constants } from "node:fs";
import { join } from "node:path";
import { randomUUID } from "node:crypto";
import { sha256, SetupError, unpackService } from "./runtime-files.js";
import { prepareUv, runProgram } from "./runtime-bootstrap.js";
import { nativeProviderEnvironment } from "./native-go-service.js";
import {
  recordNativeInstallFailure,
  type NativeInstallPhase,
} from "./native-install-diagnostics.js";
import {
  nativeServiceManifestSchema,
  type NativeServiceManifest,
} from "./native-service-manifest.js";
async function ordinary(path: string, directory = false) {
  const info = await lstat(path);
  if (
    info.isSymbolicLink() ||
    (directory ? !info.isDirectory() : !info.isFile()) ||
    (await realpath(path)) !== path
  )
    throw new SetupError(
      "native_program_path",
      "原生程序路径已改变，请核对安装目录。",
    );
}
export async function verifyNativeProgram(
  directory: string,
  input: NativeServiceManifest,
) {
  const manifest = nativeServiceManifestSchema.parse(input);
  await ordinary(directory, true);
  for (const [path, digest] of Object.entries(manifest.files)) {
    const file = join(directory, path);
    await ordinary(file);
    if (sha256(await readFile(file)) !== digest)
      throw new SetupError(
        "native_program_changed",
        "已安装程序与发布清单不符；保留程序和数据，请显式修复。",
      );
  }
  await access(join(directory, manifest.executable), constants.X_OK);
  for (const name of manifest.media?.tools ?? [])
    await access(
      join(directory, manifest.media!.directory, name),
      constants.X_OK,
    );
  return manifest;
}
export async function prepareNativeProgram(
  root: string,
  source: URL,
  directory: string,
  manifest: NativeServiceManifest,
  signal: AbortSignal,
  step: (value: string) => void,
  ports: { prepareUv: typeof prepareUv; runProgram: typeof runProgram } = {
    prepareUv,
    runProgram,
  },
) {
  const staging = directory + ".preparing-" + randomUUID();
  let phase: NativeInstallPhase = "program-prepare",
    failed = false;
  let lock: { path: string; sha256: string } | undefined;
  try {
    const exists = await lstat(directory).then(
      () => true,
      (error) => {
        if (error.code === "ENOENT") return false;
        throw error;
      },
    );
    if (exists) await verifyNativeProgram(directory, manifest);
    else {
      await mkdir(staging, { recursive: true, mode: 0o700 });
      await unpackService(
        manifest,
        new URL(manifest.payload, source),
        staging,
        signal,
        [
          manifest.executable,
          ...(manifest.media?.tools.map(
            (name) => manifest.media!.directory + "/" + name,
          ) ?? []),
        ],
      );
      signal.throwIfAborted();
      await rename(staging, directory);
    }
    if (manifest.engines.length) {
      step("准备独立专业引擎");
      phase = "uv-prepare";
      const uv = await ports.prepareUv(root, signal);
      const tools = {
        ...nativeProviderEnvironment(undefined),
        UV_CACHE_DIR: join(root, "cache", "uv"),
        UV_PYTHON_INSTALL_DIR: join(root, "tools", "python"),
        UV_PYTHON_BIN_DIR: join(root, "tools", "python-bin"),
        UV_PYTHON_PREFERENCE: "only-managed",
        VIRTUAL_ENV: undefined,
        UV_NO_PROGRESS: "1",
      };
      for (const engine of manifest.engines) {
        const project = join(directory, engine.directory);
        phase = "engine-python";
        await ports.runProgram(
          uv,
          ["python", "install", "--no-bin", engine.python],
          root,
          signal,
          tools,
        );
        phase = "engine-sync";
        lock = {
          path: join(project, "uv.lock"),
          sha256: manifest.files[engine.directory + "/uv.lock"],
        };
        await ports.runProgram(
          uv,
          ["sync", "--locked", "--no-dev", "--python", engine.python],
          project,
          signal,
          { ...tools, UV_PROJECT_ENVIRONMENT: join(project, ".venv") },
        );
        phase = "engine-verify";
        await access(join(project, ".venv/bin/python"), constants.X_OK);
      }
    }
    phase = "engine-verify";
    await verifyNativeProgram(directory, manifest);
  } catch (error) {
    failed = true;
    await recordNativeInstallFailure(
      root,
      directory,
      manifest,
      phase,
      error,
      signal.aborted,
      lock,
    );
    throw error;
  } finally {
    try {
      await rm(staging, { recursive: true, force: true });
    } catch (error) {
      if (!failed) {
        await recordNativeInstallFailure(
          root,
          directory,
          manifest,
          "program-cleanup",
          error,
          signal.aborted,
        );
        throw error;
      }
    }
  }
}
