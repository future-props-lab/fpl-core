import test, { after } from "node:test";
import assert from "node:assert/strict";
import {
  mkdtemp,
  mkdir,
  readFile,
  writeFile,
  rm,
  chmod,
  realpath,
  symlink,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { createHash } from "node:crypto";
import { build } from "esbuild";
import { zipSync } from "fflate";
import { nativeServiceManifestSchema } from "../src/native-service-manifest.ts";
const repo = fileURLToPath(new URL("../", import.meta.url));
const scratch = await realpath(
  await mkdtemp(join(tmpdir(), "fpl-presentation-engine-tests-")),
);
after(() => rm(scratch, { recursive: true, force: true }));
await symlink(
  await realpath(join(repo, "node_modules")),
  join(scratch, "node_modules"),
  "dir",
);
await build({
  entryPoints: {
    installation: join(repo, "src/native-installation.ts"),
    program: join(repo, "src/native-program.ts"),
    control: join(repo, "src/native-go-service.ts"),
  },
  outdir: scratch,
  outExtension: { ".js": ".mjs" },
  bundle: true,
  format: "esm",
  platform: "node",
  target: "node22",
  packages: "external",
});
const { nativeLaunch, nativeSetup } = await import(
  pathToFileURL(join(scratch, "installation.mjs")).href
);
const { prepareNativeProgram, verifyNativeProgram } = await import(
  pathToFileURL(join(scratch, "program.mjs")).href
);
const { nativeProviderEnvironment, NativeGoService } = await import(
  pathToFileURL(join(scratch, "control.mjs")).href
);
const sha = (v) => createHash("sha256").update(v).digest("hex");
async function fixture(t, withMedia = false, withTools = false) {
  const base = await realpath(await mkdtemp(join(scratch, "case-"))),
    root = join(base, "runtime"),
    payload = join(base, "payload"),
    directory = join(root, "services/dsh-presentation-workshop/program"),
    data = join(base, "data");
  for (const p of [root, payload, data])
    await mkdir(p, { recursive: true, mode: 0o700 });
  const source = `#!${process.execPath}\nimport{writeFileSync}from'node:fs';import{createHash}from'node:crypto';const args=process.argv.slice(3),root=args[args.indexOf('--data-root')+1];writeFileSync(${JSON.stringify(join(base, "observed.json"))},JSON.stringify({python:process.env.FPL_PRESENTATION_ENGINE_PYTHON,script:process.env.FPL_PRESENTATION_ENGINE_SCRIPT,video:process.env.FPL_VIDEO_ENGINE_SCRIPT,mediaPython:process.env.FPL_MEDIA_ENGINE_PYTHON,mediaScript:process.env.FPL_MEDIA_ENGINE_SCRIPT,mediaTools:process.env.FPL_MEDIA_ENGINE_TOOL_DIRECTORY}));const running=process.argv[2]==='start';console.log(JSON.stringify({schema_version:1,service:'dsh-presentation-workshop',runtime:'go',instance:'synthetic-instance',boot_id:running?'boot':'',data_root_sha256:createHash('sha256').update(root).digest('hex'),version:'fixture',pid:running?123:0,origin:running?'http://127.0.0.1:19398':'',running,ready:running}));`;
  const files = {
    "bin/fpl-presentation": Buffer.from(source),
    "web/index.html": Buffer.from("<main>fixture</main>"),
    "engines/presentation/engine.py": Buffer.from("# synthetic codec only\n"),
    "engines/presentation/pyproject.toml": Buffer.from(
      "[project]\nname='fixture'\nversion='1'\n",
    ),
    "engines/presentation/uv.lock": Buffer.from("version = 1\n"),
    "engines/presentation/fpl_presentation_codec/__init__.py": Buffer.from(
      "# complete package fixture\n",
    ),
  };
  if (withMedia) {
    for (const name of ["engine.py", "pyproject.toml", "uv.lock"])
      files["engines/media/" + name] = Buffer.from("# shared media " + name);
  }
  if (withTools)
    for (const name of [
      "media/manifest.json",
      "media/bin/ffmpeg",
      "media/bin/ffprobe",
      "media/bin/libsynthetic.dylib",
    ])
      files[name] = Buffer.from("# declared tool closure " + name);
  const bytes = zipSync(files),
    manifest = {
      protocol: 2,
      runtime: "go",
      id: "dsh-presentation-workshop",
      package: "@dsh-plugin-fpl/dsh-presentation-workshop",
      name: "Presentation",
      port: 19398,
      version: "fixture",
      platforms: ["darwin-arm64"],
      executable: "bin/fpl-presentation",
      web_root: "web",
      source_revisions: {
        "fpl-core": "a".repeat(40),
        "fpl-kit": "b".repeat(40),
        "presentation-workshop": "c".repeat(40),
      },
      web_input_sha256: "d".repeat(64),
      engines: [
        {
          kind: "presentation",
          directory: "engines/presentation",
          script: "engine.py",
          python: "3.13.15",
        },
      ],
      payload: "service.zip",
      sha256: sha(bytes),
      byte_size: bytes.length,
      expanded_size: Object.values(files).reduce((n, b) => n + b.length, 0),
      files: Object.fromEntries(
        Object.entries(files).map(([p, b]) => [p, sha(b)]),
      ),
    };
  if (withMedia)
    manifest.engines.push({
      kind: "media",
      directory: "engines/media",
      script: "engine.py",
      python: "3.13.15",
    });
  if (withTools)
    manifest.media = { directory: "media/bin", tools: ["ffmpeg", "ffprobe"] };
  await writeFile(join(payload, "service.zip"), bytes, { mode: 0o600 });
  return { base, root, payload, directory, data, manifest };
}
function hostEnvironment(t) {
  const keys = [
    "FPL_PRESENTATION_ENGINE_PYTHON",
    "FPL_PRESENTATION_ENGINE_SCRIPT",
    "FPL_MEDIA_ENGINE_PYTHON",
    "FPL_MEDIA_ENGINE_SCRIPT",
    "FPL_MEDIA_ENGINE_TOOL_DIRECTORY",
    "FPL_VIDEO_ENGINE_SCRIPT",
  ];
  const old = Object.fromEntries(keys.map((k) => [k, process.env[k]]));
  for (const k of keys) process.env[k] = "/private/tmp/undeclared-" + k;
  t.after(() => {
    for (const [k, v] of Object.entries(old)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  });
  return keys;
}
test("presentation engine declaration belongs only to the exact provider and same payload", async (t) => {
  const f = await fixture(t);
  assert(nativeServiceManifestSchema.safeParse(f.manifest).success);
  for (const patch of [
    { engines: [{ ...f.manifest.engines[0], script: "alternate.py" }] },
    {
      engines: [
        { ...f.manifest.engines[0], export_script: "export_engine.py" },
      ],
    },
    { media: { directory: "media/bin", tools: ["ffmpeg", "ffprobe"] } },
    {
      files: Object.fromEntries(
        Object.entries(f.manifest.files).filter(
          ([p]) => !p.endsWith("uv.lock"),
        ),
      ),
    },
    { engines: [{ ...f.manifest.engines[0], directory: "../presentation" }] },
  ])
    assert(
      !nativeServiceManifestSchema.safeParse({ ...f.manifest, ...patch })
        .success,
    );
  const foreign = {
    ...f.manifest,
    id: "dsh-thought-workshop",
    package: "@dsh-plugin-fpl/dsh-thought-workshop",
    executable: "bin/fpl-thought",
    source_revisions: {
      ...f.manifest.source_revisions,
      "thought-workshop": "e".repeat(40),
    },
    files: { ...f.manifest.files, "bin/fpl-thought": "f".repeat(64) },
  };
  assert(!nativeServiceManifestSchema.safeParse(foreign).success);
});
test("locked presentation preparation and setup/control use verified package paths and mask Host overrides", async (t) => {
  const f = await fixture(t),
    keys = hostEnvironment(t),
    calls = [];
  await prepareNativeProgram(
    f.root,
    pathToFileURL(join(f.payload, "service.json")),
    f.directory,
    f.manifest,
    new AbortController().signal,
    () => {},
    {
      prepareUv: async () => "/explicit/uv",
      runProgram: async (program, args, cwd, signal, environment) => {
        const merged = { ...process.env, ...environment };
        for (const k of keys)
          assert.equal(
            merged[k],
            undefined,
            "dependency preparation inherited " + k,
          );
        calls.push({ program, args, cwd, environment });
        if (args[0] === "sync") {
          assert(args.includes("--locked"));
          assert(args.includes("--no-dev"));
          assert.equal(
            environment.UV_PROJECT_ENVIRONMENT,
            join(f.directory, "engines/presentation/.venv"),
          );
          const python = join(environment.UV_PROJECT_ENVIRONMENT, "bin/python");
          await mkdir(dirname(python), { recursive: true });
          await writeFile(python, "#!/bin/sh\nexit 0\n", { mode: 0o700 });
        }
      },
    },
  );
  assert.equal(calls.length, 2);
  assert.deepEqual(calls[0].args, ["python", "install", "--no-bin", "3.13.15"]);
  assert.equal(calls[1].cwd, join(f.directory, "engines/presentation"));
  await verifyNativeProgram(f.directory, f.manifest);
  const native = { runtime: "go", dataRoot: f.data, manifest: f.manifest },
    options = nativeLaunch(f.directory, native);
  assert.equal(
    options.environment.FPL_PRESENTATION_ENGINE_PYTHON,
    join(f.directory, "engines/presentation/.venv/bin/python"),
  );
  assert.equal(
    options.environment.FPL_PRESENTATION_ENGINE_SCRIPT,
    join(f.directory, "engines/presentation/engine.py"),
  );
  assert.equal(
    nativeProviderEnvironment(options.environment).FPL_VIDEO_ENGINE_SCRIPT,
    undefined,
  );
  await nativeSetup(
    f.directory,
    native,
    "connect-core",
    [],
    new AbortController().signal,
  );
  let got = JSON.parse(await readFile(join(f.base, "observed.json"), "utf8"));
  assert.equal(got.script, options.environment.FPL_PRESENTATION_ENGINE_SCRIPT);
  assert.equal(got.python, options.environment.FPL_PRESENTATION_ENGINE_PYTHON);
  assert.equal(got.video, undefined);
  await new NativeGoService(
    f.manifest.id,
    "http://127.0.0.1:19398",
    options,
  ).command("start");
  got = JSON.parse(await readFile(join(f.base, "observed.json"), "utf8"));
  assert.equal(got.script, options.environment.FPL_PRESENTATION_ENGINE_SCRIPT);
  assert.equal(got.video, undefined);
  const module = join(
    f.directory,
    "engines/presentation/fpl_presentation_codec/__init__.py",
  );
  await writeFile(module, "changed");
  await assert.rejects(
    verifyNativeProgram(f.directory, f.manifest),
    (e) => e.code === "native_program_changed",
  );
  await rm(module);
  await symlink(join(f.directory, "engines/presentation/engine.py"), module);
  await assert.rejects(
    verifyNativeProgram(f.directory, f.manifest),
    (e) => e.code === "native_program_path",
  );
});

test("shared media has its own locked environment beside Presentation and cannot borrow FFmpeg or Host paths", async (t) => {
  const f = await fixture(t, true),
    keys = hostEnvironment(t),
    synced = [];
  assert(nativeServiceManifestSchema.safeParse(f.manifest).success);
  const thought = {
    ...f.manifest,
    id: "dsh-thought-workshop",
    package: "@dsh-plugin-fpl/dsh-thought-workshop",
    executable: "bin/fpl-thought",
    source_revisions: {
      ...f.manifest.source_revisions,
      "thought-workshop": "e".repeat(40),
    },
    files: { ...f.manifest.files, "bin/fpl-thought": "f".repeat(64) },
    engines: [f.manifest.engines[1]],
  };
  assert(nativeServiceManifestSchema.safeParse(thought).success);
  const thoughtLaunch = nativeLaunch(f.directory, {
    runtime: "go",
    dataRoot: f.data,
    manifest: thought,
  });
  assert.equal(
    thoughtLaunch.environment.FPL_PRESENTATION_ENGINE_PYTHON,
    undefined,
  );
  assert.equal(
    thoughtLaunch.environment.FPL_MEDIA_ENGINE_SCRIPT,
    join(f.directory, "engines/media/engine.py"),
  );
  for (const patch of [
    {
      engines: f.manifest.engines.map((e) =>
        e.kind === "media" ? { ...e, script: "other.py" } : e,
      ),
    },
    {
      engines: f.manifest.engines.map((e) =>
        e.kind === "media" ? { ...e, media_script: "media_engine.py" } : e,
      ),
    },
    { engines: [...f.manifest.engines, f.manifest.engines[1]] },
    {
      files: Object.fromEntries(
        Object.entries(f.manifest.files).filter(
          ([p]) => p !== "engines/media/uv.lock",
        ),
      ),
    },
    { media: { directory: "media/bin", tools: ["ffmpeg", "ffprobe"] } },
  ])
    assert(
      !nativeServiceManifestSchema.safeParse({ ...f.manifest, ...patch })
        .success,
    );
  await prepareNativeProgram(
    f.root,
    pathToFileURL(join(f.payload, "service.json")),
    f.directory,
    f.manifest,
    new AbortController().signal,
    () => {},
    {
      prepareUv: async () => "/explicit/uv",
      runProgram: async (program, args, cwd, signal, env) => {
        for (const key of keys)
          assert.equal({ ...process.env, ...env }[key], undefined);
        if (args[0] === "sync") {
          synced.push(cwd);
          assert(args.includes("--locked"));
          assert.equal(env.UV_PROJECT_ENVIRONMENT, join(cwd, ".venv"));
          const python = join(env.UV_PROJECT_ENVIRONMENT, "bin/python");
          await mkdir(dirname(python), { recursive: true });
          await writeFile(python, "#!/bin/sh\nexit 0\n", { mode: 0o700 });
        }
      },
    },
  );
  assert.deepEqual(synced, [
    join(f.directory, "engines/presentation"),
    join(f.directory, "engines/media"),
  ]);
  const native = { runtime: "go", dataRoot: f.data, manifest: f.manifest },
    launch = nativeLaunch(f.directory, native);
  assert.equal(
    launch.environment.FPL_MEDIA_ENGINE_PYTHON,
    join(f.directory, "engines/media/.venv/bin/python"),
  );
  assert.equal(
    launch.environment.FPL_MEDIA_ENGINE_SCRIPT,
    join(f.directory, "engines/media/engine.py"),
  );
  assert.notEqual(
    launch.environment.FPL_MEDIA_ENGINE_PYTHON,
    launch.environment.FPL_PRESENTATION_ENGINE_PYTHON,
  );
  assert.equal(
    nativeProviderEnvironment(launch.environment).FPL_VIDEO_ENGINE_SCRIPT,
    undefined,
  );
  const control = new NativeGoService(
    f.manifest.id,
    "http://127.0.0.1:19398",
    launch,
  );
  await control.command("start");
  const observed = JSON.parse(
    await readFile(join(f.base, "observed.json"), "utf8"),
  );
  assert.equal(
    observed.mediaPython,
    launch.environment.FPL_MEDIA_ENGINE_PYTHON,
  );
  assert.equal(
    observed.mediaScript,
    launch.environment.FPL_MEDIA_ENGINE_SCRIPT,
  );
  await writeFile(
    join(f.directory, "engines/media/engine.py"),
    "# changed shared worker\n",
  );
  await assert.rejects(() => verifyNativeProgram(f.directory, f.manifest));
});

test("Presentation and Thought media tools bind verified same-payload inventory and never borrow Host overrides", async (t) => {
  const f = await fixture(t, true, true),
    keys = hostEnvironment(t);
  assert(nativeServiceManifestSchema.safeParse(f.manifest).success);
  const thought = {
    ...f.manifest,
    id: "dsh-thought-workshop",
    package: "@dsh-plugin-fpl/dsh-thought-workshop",
    executable: "bin/fpl-thought",
    source_revisions: {
      ...f.manifest.source_revisions,
      "thought-workshop": "e".repeat(40),
    },
    files: { ...f.manifest.files, "bin/fpl-thought": "f".repeat(64) },
    engines: [f.manifest.engines[1]],
  };
  for (const manifest of [f.manifest, thought]) {
    assert(nativeServiceManifestSchema.safeParse(manifest).success);
    const launch = nativeLaunch(f.directory, {
      runtime: "go",
      dataRoot: f.data,
      manifest,
    });
    assert.equal(
      launch.environment.FPL_MEDIA_ENGINE_TOOL_DIRECTORY,
      join(f.directory, "media/bin"),
    );
    assert.equal(
      nativeProviderEnvironment(launch.environment)
        .FPL_MEDIA_ENGINE_TOOL_DIRECTORY,
      join(f.directory, "media/bin"),
    );
    assert.equal(launch.environment.FPL_VIDEO_ENGINE_TOOL_DIRECTORY, undefined);
    assert.equal(launch.environment.FPL_AGENT_ENGINE_TOOL_DIRECTORY, undefined);
    for (const patch of [
      { engines: manifest.engines.filter((e) => e.kind !== "media") },
      {
        files: Object.fromEntries(
          Object.entries(manifest.files).filter(
            ([name]) => name !== "media/bin/ffprobe",
          ),
        ),
      },
      {
        files: Object.fromEntries(
          Object.entries(manifest.files).filter(
            ([name]) => name !== "media/manifest.json",
          ),
        ),
      },
    ])
      assert(
        !nativeServiceManifestSchema.safeParse({ ...manifest, ...patch })
          .success,
      );
  }
  await prepareNativeProgram(
    f.root,
    pathToFileURL(join(f.payload, "service.json")),
    f.directory,
    f.manifest,
    new AbortController().signal,
    () => {},
    {
      prepareUv: async () => "/explicit/uv",
      runProgram: async (program, args, cwd, signal, env) => {
        for (const key of keys)
          assert.equal({ ...process.env, ...env }[key], undefined);
        if (args[0] === "sync") {
          const python = join(env.UV_PROJECT_ENVIRONMENT, "bin/python");
          await mkdir(dirname(python), { recursive: true });
          await writeFile(python, "#!/bin/sh\nexit 0\n", { mode: 0o700 });
        }
      },
    },
  );
  const options = nativeLaunch(f.directory, {
    runtime: "go",
    dataRoot: f.data,
    manifest: f.manifest,
    toolDirectory: "/private/tmp/old-untrusted",
  });
  await new NativeGoService(
    f.manifest.id,
    "http://127.0.0.1:19398",
    options,
  ).command("start");
  assert.equal(
    JSON.parse(await readFile(join(f.base, "observed.json"), "utf8"))
      .mediaTools,
    join(f.directory, "media/bin"),
  );
  const without = nativeLaunch(f.directory, {
    runtime: "go",
    dataRoot: f.data,
    manifest: { ...f.manifest, media: undefined },
  });
  assert.equal(
    nativeProviderEnvironment(without.environment)
      .FPL_MEDIA_ENGINE_TOOL_DIRECTORY,
    undefined,
  );
  const library = join(f.directory, "media/bin/libsynthetic.dylib");
  await writeFile(library, "changed");
  await assert.rejects(
    verifyNativeProgram(f.directory, f.manifest),
    (e) => e.code === "native_program_changed",
  );
});
