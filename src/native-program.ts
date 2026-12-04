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
import { delimiter, join } from "node:path";
import { randomUUID } from "node:crypto";
import {
  formalDirectory,
  sha256,
  SetupError,
  unpackService,
} from "./runtime-files.js";
import { prepareUv, runProgram } from "./runtime-bootstrap.js";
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
  return manifest;
}
export async function prepareNativeProgram(
  root: string,
  source: URL,
  directory: string,
  manifest: NativeServiceManifest,
  signal: AbortSignal,
  step: (value: string) => void,
) {
  const staging = directory + ".preparing-" + randomUUID();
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
        [manifest.executable],
      );
      signal.throwIfAborted();
      await rename(staging, directory);
    }
    if (manifest.engines.length) {
      step("准备独立专业引擎");
      const uv = await prepareUv(root, signal);
      const tools = {
        UV_CACHE_DIR: join(root, "cache", "uv"),
        UV_PYTHON_INSTALL_DIR: join(root, "tools", "python"),
        UV_PYTHON_BIN_DIR: join(root, "tools", "python-bin"),
        UV_PYTHON_PREFERENCE: "only-managed",
        VIRTUAL_ENV: undefined,
        UV_NO_PROGRESS: "1",
      };
      for (const engine of manifest.engines) {
        const project = join(directory, engine.directory);
        await runProgram(
          uv,
          ["python", "install", "--no-bin", engine.python],
          root,
          signal,
          tools,
        );
        await runProgram(
          uv,
          ["sync", "--locked", "--no-dev", "--python", engine.python],
          project,
          signal,
          { ...tools, UV_PROJECT_ENVIRONMENT: join(project, ".venv") },
        );
        await access(join(project, ".venv/bin/python"), constants.X_OK);
      }
    }
    await verifyNativeProgram(directory, manifest);
  } finally {
    await rm(staging, { recursive: true, force: true });
  }
}
export async function nativeToolDirectory() {
  for (const directory of (process.env.PATH || "").split(delimiter)) {
    try {
      await access(join(directory, "ffmpeg"), constants.X_OK);
      await access(join(directory, "ffprobe"), constants.X_OK);
      return formalDirectory(await realpath(directory));
    } catch {}
  }
  return undefined;
}
