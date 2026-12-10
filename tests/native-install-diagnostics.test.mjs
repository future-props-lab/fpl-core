/** Synthetic uv/provider failures; only the diagnostic filesystem writes are real. */
import test, { after } from "node:test";
import assert from "node:assert/strict";
import {
  mkdtemp,
  mkdir,
  readFile,
  writeFile,
  chmod,
  rm,
  realpath,
  stat,
  symlink,
} from "node:fs/promises";
import { join, dirname } from "node:path";
import { tmpdir } from "node:os";
import { pathToFileURL, fileURLToPath } from "node:url";
import { createHash } from "node:crypto";
import { build } from "esbuild";

const compiled = await mkdtemp(join(tmpdir(), "fpl-native-diagnostic-build-"));
after(() => rm(compiled, { recursive: true, force: true }));
await build({
  entryPoints: [
    fileURLToPath(new URL("../src/native-program.ts", import.meta.url)),
    fileURLToPath(new URL("../src/native-installation.ts", import.meta.url)),
  ],
  outdir: compiled,
  outExtension: { ".js": ".mjs" },
  bundle: true,
  platform: "node",
  format: "esm",
  target: "node22",
});
const { prepareNativeProgram } = await import(
  pathToFileURL(join(compiled, "native-program.mjs"))
);
const { nativeSetup } = await import(
  pathToFileURL(join(compiled, "native-installation.mjs"))
);
const sha = (body) => createHash("sha256").update(body).digest("hex");
async function fixture(
  t,
  provider = `#!${process.execPath}\nprocess.exit(0);`,
) {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "fpl-native-diagnostic-")),
  );
  await chmod(root, 0o700);
  t.after(() => rm(root, { recursive: true, force: true }));
  const directory = join(root, "services/dsh-thought-workshop", "a".repeat(64));
  const files = {
    "bin/fpl-thought": provider,
    "web/index.html": "<main>Synthetic</main>",
    "engines/agent/engine.py": "# synthetic",
    "engines/agent/pyproject.toml": "[project]\nname='synthetic'\n",
    "engines/agent/uv.lock":
      'version = 1\n\n[[package]]\nname = "websockets"\nversion = "15.0.1"\n',
  };
  for (const [name, body] of Object.entries(files)) {
    const path = join(directory, name);
    await mkdir(dirname(path), { recursive: true, mode: 0o700 });
    await writeFile(path, body, {
      mode: name === "bin/fpl-thought" ? 0o700 : 0o600,
    });
  }
  const manifest = {
    protocol: 2,
    runtime: "go",
    id: "dsh-thought-workshop",
    package: "@dsh-plugin-fpl/dsh-thought-workshop",
    name: "Synthetic",
    port: 19398,
    version: "fixture",
    platforms: ["darwin-arm64"],
    executable: "bin/fpl-thought",
    web_root: "web",
    source_revisions: { "fpl-core": "1".repeat(40), "thought-workshop": "2".repeat(40) },
    web_input_sha256: "3".repeat(64),
    engines: [
      {
        kind: "agent",
        directory: "engines/agent",
        script: "engine.py",
        python: "3.13.15",
      },
    ],
    payload: "service.zip",
    sha256: "a".repeat(64),
    byte_size: 1,
    expanded_size: 1,
    files: Object.fromEntries(
      Object.entries(files).map(([name, body]) => [name, sha(body)]),
    ),
  };
  const log = join(root, "logs/dsh-thought-workshop-native-install.log");
  return {
    root,
    directory,
    manifest,
    log,
    async read() {
      const raw = await readFile(log, "utf8");
      return { raw, value: JSON.parse(raw) };
    },
  };
}
const secret = "synthetic-never-log-grant-password-token";
function failure(
  code = 17,
  stderr = `error: Failed to download \`websockets==15.0.1\`\n  cause: Network connectivity is disabled\nBearer ${secret}\npassword=${secret}`,
) {
  return Object.assign(new Error(secret), {
    code,
    stderr,
    stdout: secret,
    env: { PASSWORD: secret },
    args: ["--authorization-file", secret],
  });
}
async function prepare(f, error, options = {}) {
  const controller = options.controller || new AbortController();
  const calls = [];
  const result = prepareNativeProgram(
    f.root,
    pathToFileURL(join(f.root, "service.json")),
    f.directory,
    f.manifest,
    controller.signal,
    () => {},
    {
      prepareUv: async () => {
        if (options.uv) throw error;
        return "/synthetic/uv";
      },
      runProgram: async (program, args) => {
        calls.push(args[0]);
        if (args[0] === "sync") {
          await options.before?.();
          if (error) throw error;
          const python = join(f.directory, "engines/agent/.venv/bin/python");
          await mkdir(dirname(python), { recursive: true });
          await writeFile(python, "synthetic generated interpreter", {
            mode: 0o700,
          });
        }
        return { stdout: secret, stderr: secret };
      },
    },
  );
  return { result, calls };
}

test("failed uv sync writes a private bounded phase/exit/dependency projection and rethrows the exact original error", async (t) => {
  const f = await fixture(t),
    problem = failure();
  problem.stderr += secret.repeat(50000);
  problem.stdout = secret.repeat(50000);
  const { result, calls } = await prepare(f, problem);
  await assert.rejects(result, (error) => error === problem);
  assert.deepEqual(calls, ["python", "sync"]);
  const { raw, value } = await f.read();
  assert.equal(value.phase, "engine-sync");
  assert.equal(value.step, "按锁文件准备专业引擎依赖");
  assert.equal(value.status, "failed");
  assert.equal(value.code, "program_failed");
  assert.equal(value.exit_code, 17);
  assert.deepEqual(value.dependency, {
    name: "websockets",
    version: "15.0.1",
    hint: "offline-cache-missing",
  });
  assert.equal(value.provider_output, "[redacted]");
  assert(!raw.includes(secret));
  assert(!raw.includes("authorization-file"));
  assert(Buffer.byteLength(raw) <= 4096);
  assert.equal((await stat(f.log)).mode & 0o777, 0o600);
  assert.equal((await stat(dirname(f.log))).mode & 0o777, 0o700);
  const again = await prepare(f, problem);
  await assert.rejects(again.result, (error) => error === problem);
  assert(
    Buffer.byteLength((await f.read()).raw) <= 4096,
    "retry appended an unbounded history",
  );
});

test("unknown output and unverified dependency names or changed locks remain redacted", async (t) => {
  for (const kind of ["unknown-name", "unknown-output", "changed-lock"]) {
    const f = await fixture(t);
    const stderr =
      kind === "unknown-name"
        ? `error: Failed to download \`credential==123456\`\n${secret}`
        : kind === "unknown-output"
          ? secret
          : undefined;
    const problem = failure(1, stderr);
    const { result } = await prepare(f, problem, {
      before:
        kind === "changed-lock"
          ? () =>
              writeFile(
                join(f.directory, "engines/agent/uv.lock"),
                '[[package]]\nname = "websockets"\nversion = "15.0.1"\n# changed',
              )
          : undefined,
    });
    await assert.rejects(result, (error) => error === problem);
    const { raw, value } = await f.read();
    assert.equal(value.dependency, undefined, kind);
    assert.equal(value.provider_output, "[redacted]");
    assert(!raw.includes(secret));
    assert(!raw.includes("credential"));
  }
});

test("uv bootstrap and cancellation retain safe phase/code without exposing arbitrary abort reasons", async (t) => {
  const f = await fixture(t),
    problem = Object.assign(new Error(secret), {
      code: "ENOENT",
      stderr: secret,
    });
  const bootstrap = await prepare(f, problem, { uv: true });
  await assert.rejects(bootstrap.result, (error) => error === problem);
  assert.equal((await f.read()).value.phase, "uv-prepare");
  assert.equal((await f.read()).value.code, "ENOENT");
  const controller = new AbortController(),
    cancelled = new Error(secret);
  const attempt = await prepare(f, cancelled, {
    controller,
    before: () => controller.abort(cancelled),
  });
  await assert.rejects(attempt.result, (error) => error === cancelled);
  const { raw, value } = await f.read();
  assert.equal(value.status, "cancelled");
  assert.equal(value.code, "cancelled");
  assert(!raw.includes(secret));
});

test("success does not manufacture failure logs", async (t) => {
  const f = await fixture(t);
  const { result, calls } = await prepare(f);
  await result;
  assert.deepEqual(calls, ["python", "sync"]);
  await assert.rejects(stat(f.log), { code: "ENOENT" });
});

test("logging IO errors, linked logs and unknown log directories do not replace the primary failure or adopt another location", async (t) => {
  for (const kind of ["file", "link", "public-directory"]) {
    const f = await fixture(t),
      problem = failure();
    const logs = join(f.root, "logs");
    if (kind === "file") await writeFile(logs, "keep unknown", { mode: 0o600 });
    if (kind === "link") {
      const outside = join(f.root, "untouched");
      await mkdir(outside, { mode: 0o700 });
      await symlink(outside, logs, "dir");
    }
    if (kind === "public-directory") {
      await mkdir(logs, { mode: 0o755 });
      await chmod(logs, 0o755);
    }
    const attempt = await prepare(f, problem);
    await assert.rejects(attempt.result, (error) => error === problem);
    if (kind === "link")
      await assert.rejects(
        stat(join(f.root, "untouched/core-native-install.log")),
        { code: "ENOENT" },
      );
    if (kind === "file")
      assert.equal(await readFile(logs, "utf8"), "keep unknown");
    if (kind === "public-directory")
      assert.equal((await stat(logs)).mode & 0o777, 0o755);
  }
});

test("provider connect failure records only stage and exit code, never grant arguments or stdout", async (t) => {
  const f = await fixture(
    t,
    `#!${process.execPath}\nprocess.stdout.write(${JSON.stringify(secret)});process.stderr.write(${JSON.stringify("password=" + secret)});process.exit(23);`,
  );
  await assert.rejects(
    nativeSetup(
      f.directory,
      {
        runtime: "go",
        dataRoot: join(f.root, "fresh-data"),
        manifest: f.manifest,
      },
      "connect-core",
      ["--authorization-file", secret],
    ),
    (error) =>
      error.code === "native_setup_unconfirmed" &&
      !error.message.includes(secret),
  );
  const { raw, value } = await f.read();
  assert.equal(value.phase, "provider-connect-core");
  assert.equal(value.exit_code, 23);
  assert(!raw.includes(secret));
  assert(!raw.includes("authorization-file"));
  assert(!raw.includes("fresh-data"));
});

test("foreign program layouts and unknown existing diagnostic records are not adopted", async (t) => {
  for (const kind of ["layout", "unknown-record"]) {
    const f = await fixture(t),
      problem = failure();
    if (kind === "layout") {
      f.root = dirname(f.root);
    } else {
      await mkdir(dirname(f.log), { mode: 0o700 });
      await writeFile(f.log, "unknown existing diagnostic", { mode: 0o600 });
    }
    const attempt = await prepare(f, problem);
    await assert.rejects(attempt.result, (error) => error === problem);
    if (kind === "layout")
      await assert.rejects(stat(f.log), { code: "ENOENT" });
    else
      assert.equal(
        await readFile(f.log, "utf8"),
        "unknown existing diagnostic",
      );
  }
});

test("provider parent preparation errors retain their original filesystem code and a safe phase log", async (t) => {
  const f = await fixture(t);
  await writeFile(join(f.root, "blocked"), "do not replace", { mode: 0o600 });
  await assert.rejects(
    nativeSetup(
      f.directory,
      {
        runtime: "go",
        dataRoot: join(f.root, "blocked", "fresh-data"),
        manifest: f.manifest,
      },
      "init",
    ),
    (error) => ["EEXIST", "ENOTDIR"].includes(error.code),
  );
  const { raw, value } = await f.read();
  assert.equal(value.phase, "provider-init");
  assert(["EEXIST", "ENOTDIR"].includes(value.code));
  assert(!raw.includes("blocked"));
  assert.equal(
    await readFile(join(f.root, "blocked"), "utf8"),
    "do not replace",
  );
});
