/** Synthetic provider CLI boundary tests. Actual binaries are covered by workspace Harness. */
import test from "node:test";
import assert from "node:assert/strict";
import {
  mkdtemp,
  mkdir,
  readFile,
  writeFile,
  rm,
  realpath,
  stat,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { createHash } from "node:crypto";
import { zipSync, strToU8 } from "fflate";
import { RuntimeManager } from "../lib/runtime-manager.js";
import { privateJson } from "../lib/runtime-files.js";
const sha = (v) => createHash("sha256").update(v).digest("hex");
async function fixture(t, id = "dsh-presentation-workshop") {
  const base = await realpath(
      await mkdtemp(join(tmpdir(), "fpl-native-install-")),
    ),
    root = join(base, "runtime"),
    data = join(base, "data"),
    payload = join(base, "payload");
  await mkdir(payload);
  const prior = {
    data: process.env.DSH_FPL_DATA_ROOT,
    storage: process.env.DSH_FPL_STORAGE_CONFIG,
  };
  process.env.DSH_FPL_DATA_ROOT = data;
  process.env.DSH_FPL_STORAGE_CONFIG = join(base, "absent-storage.json");
  t.after(async () => {
    if (prior.data === undefined) delete process.env.DSH_FPL_DATA_ROOT;
    else process.env.DSH_FPL_DATA_ROOT = prior.data;
    if (prior.storage === undefined) delete process.env.DSH_FPL_STORAGE_CONFIG;
    else process.env.DSH_FPL_STORAGE_CONFIG = prior.storage;
    await rm(base, { recursive: true, force: true });
  });
  const command = id === "core" ? "fpl-core" : "fpl-presentation";
  const source = `#!${process.execPath}
import {readFileSync,writeFileSync,appendFileSync,mkdirSync,existsSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {dirname,join} from 'node:path';
const base=${JSON.stringify(base)},id=${JSON.stringify(id)},action=process.argv[2],args=process.argv.slice(3),root=args[args.indexOf('--data-root')+1];
appendFileSync(join(base,'calls'),JSON.stringify({action,args})+'\\n');
if(action==='init'||action==='connect-core'){if(!existsSync(dirname(root)))process.exit(3);mkdirSync(root,{recursive:true});writeFileSync(join(root,'initialized'),'yes');}
if(!existsSync(join(root,'initialized')))process.exit(2);
if(action==='connect-core'){const grant=JSON.parse(readFileSync(args[args.indexOf('--authorization-file')+1],'utf8'));console.log(JSON.stringify({status:'ready',application:id,account_id:grant.account_id,origin:'http://127.0.0.1:19398'}));process.exit(0);}
if(action==='bootstrap-link'){console.log(JSON.stringify({needs_setup:true,url:'http://127.0.0.1:19398/setup/first-admin#bootstrap_token=synthetic-one-time-proof-0123456789'}));process.exit(0);}
let running=false;try{running=readFileSync(join(root,'running'),'utf8')==='yes';}catch{}
if(action==='start')running=true;if(action==='stop')running=false;writeFileSync(join(root,'running'),running?'yes':'no');
console.log(JSON.stringify({schema_version:1,service:id==='core'?'fpl-core':id,runtime:'go',instance:'fixture-instance',boot_id:running?'fixture-boot':'',data_root_sha256:createHash('sha256').update(root).digest('hex'),version:'fixture',pid:running?123:0,origin:running?'http://127.0.0.1:19398':'',running,ready:running}));`;
  const files = {
    ["bin/" + command]: strToU8(source),
    "web/index.html": strToU8("<main>synthetic CLI fixture</main>"),
  };
  const bytes = zipSync(files),
    manifest = {
      protocol: 2,
      runtime: "go",
      id,
      package: "@dsh-plugin-fpl/" + (id === "core" ? "dsh-core" : id),
      name: id,
      port: 19398,
      version: "fixture",
      platforms: ["darwin-arm64", "darwin-x64"],
      executable: "bin/" + command,
      web_root: "web",
      source_revisions: {
        "fpl-core": "1".repeat(40),
        "fpl-kit": "2".repeat(40),
        "presentation-workshop": "3".repeat(40),
      },
      web_input_sha256: "4".repeat(64),
      engines: [],
      payload: "service.zip",
      sha256: sha(bytes),
      byte_size: bytes.length,
      expanded_size: Object.values(files).reduce((n, b) => n + b.length, 0),
      files: Object.fromEntries(
        Object.entries(files).map(([name, value]) => [name, sha(value)]),
      ),
    };
  await writeFile(join(payload, "service.json"), JSON.stringify(manifest));
  await writeFile(join(payload, "service.zip"), bytes);
  const manager = new RuntimeManager(root),
    options = {
      id,
      endpoint: "http://127.0.0.1:19398",
      manifest: pathToFileURL(join(payload, "service.json")),
      installation: pathToFileURL(join(payload, "absent.json")),
      keepRunningOnDispose: true,
    },
    handle = manager.register(options);
  t.after(() => manager.dispose());
  const calls = async () =>
    readFile(join(base, "calls"), "utf8").then(
      (s) => s.trim().split("\n").map(JSON.parse),
      () => [],
    );
  return {
    base,
    root,
    data,
    payload,
    manifest,
    manager,
    handle,
    options,
    calls,
  };
}
test("native application installation remains program-only until its provider confirms a grant", async (t) => {
  const f = await fixture(t);
  await f.manager.install(f.options.id);
  await f.manager.wait(f.options.id);
  const record = await f.manager.record(f.options.id);
  assert.equal(record.native.runtime, "go");
  assert.equal((await f.manager.status())[0].phase, "awaiting_authorization");
  await assert.rejects(stat(record.native.dataRoot), { code: "ENOENT" });
  assert.deepEqual(await f.calls(), []);
  await f.handle.stop();
  assert.deepEqual(await f.calls(), []);
  await assert.rejects(
    f.handle.start(),
    (e) => e.code === "setup_authorization_required",
  );
  const target = await f.manager.authorizationTarget(f.options.id);
  assert.equal(target.expected_account, null);
  await f.manager.applyAuthorization(f.options.id, {
    account_id: "synthetic-account",
  });
  assert.equal(
    (await f.manager.record(f.options.id)).account,
    "synthetic-account",
  );
  assert.equal(
    (await f.manager.launchOptions(f.options.id)).serviceDirectory,
    undefined,
  );
  await assert.rejects(stat(join(record.native.dataRoot, "plugin.json")), {
    code: "ENOENT",
  });
  await f.handle.start();
  await f.handle.dispose();
  assert.equal((await f.calls()).filter((c) => c.action === "stop").length, 0);
  const again = f.manager.register(f.options);
  await again.stop();
  assert.equal((await again.nativeStatus()).running, false);
  await again.dispose();
  assert.equal((await f.calls()).filter((c) => c.action === "init").length, 0);
});
test("Core initializes only during explicit install and repair never repeats initialization", async (t) => {
  const f = await fixture(t, "core");
  assert.deepEqual(await f.calls(), []);
  await f.manager.install("core");
  await f.manager.wait("core");
  assert.equal((await f.handle.nativeStatus()).ready, true);
  const dashboard = await f.manager.openDashboard();
  assert.equal(new URL(dashboard.url).pathname, "/setup/first-admin");
  await f.manager.install("core");
  await f.manager.wait("core");
  assert.equal((await f.calls()).filter((c) => c.action === "init").length, 1);
  assert(
    !(await f.calls()).some((c) =>
      c.args.includes("--development-local-session"),
    ),
  );
  await f.handle.stop();
  await f.handle.dispose();
});
test("legacy installations cannot be replaced by an empty native library", async (t) => {
  const f = await fixture(t),
    directory = join(f.root, "services", f.options.id, "0".repeat(64));
  await mkdir(directory, { recursive: true });
  await writeFile(join(directory, "retained"), "legacy");
  await privateJson(join(f.root, "records", f.options.id + ".json"), {
    directory,
    sha256: "0".repeat(64),
    version: "legacy",
    account: "owner",
  });
  await f.manager.install(f.options.id);
  await f.manager.wait(f.options.id);
  assert.equal(
    (await f.manager.status())[0].error.code,
    "native_migration_required",
  );
  assert.equal(await readFile(join(directory, "retained"), "utf8"), "legacy");
  assert.deepEqual(await f.calls(), []);
});
test("changed native program bytes fail before provider execution and preserve the recorded root", async (t) => {
  const f = await fixture(t);
  await f.manager.install(f.options.id);
  await f.manager.wait(f.options.id);
  await f.manager.applyAuthorization(f.options.id, { account_id: "owner" });
  const record = await f.manager.record(f.options.id);
  await writeFile(
    join(record.directory, record.native.manifest.executable),
    "changed",
  );
  const prior = (await f.calls()).length;
  await assert.rejects(
    f.handle.start(),
    (e) => e.code === "native_program_changed",
  );
  assert.equal((await f.calls()).length, prior);
  assert.equal((await f.manager.record(f.options.id)).account, "owner");
});
