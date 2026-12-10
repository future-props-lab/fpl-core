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
  chmod,
  rename,
  symlink,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { createHash } from "node:crypto";
import { zipSync, strToU8 } from "fflate";
import { RuntimeManager } from "../lib/runtime-manager.js";
import { privateJson } from "../lib/runtime-files.js";
const sha = (v) => createHash("sha256").update(v).digest("hex");
async function fixture(
  t,
  id = "dsh-presentation-workshop",
  environmentKeys = [],
) {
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
  const command = "fpl-presentation";
  const source = `#!${process.execPath}
import {readFileSync,writeFileSync,appendFileSync,mkdirSync,existsSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {dirname,join} from 'node:path';
const base=${JSON.stringify(base)},id=${JSON.stringify(id)},action=process.argv[2],args=process.argv.slice(3),root=args[args.indexOf('--data-root')+1];
appendFileSync(join(base,'calls'),JSON.stringify({action,args,environment:Object.fromEntries(${JSON.stringify(environmentKeys)}.map(key=>[key,process.env[key]]))})+'\\n');
if(action==='init'){if(!existsSync(dirname(root)))process.exit(3);mkdirSync(root,{recursive:true});writeFileSync(join(root,'initialized'),'yes');}
if(!existsSync(join(root,'initialized')))process.exit(2);
let running=false;try{running=readFileSync(join(root,'running'),'utf8')==='yes';}catch{}
if(action==='start')running=true;if(action==='stop')running=false;writeFileSync(join(root,'running'),running?'yes':'no');
console.log(JSON.stringify({schema_version:1,service:id,runtime:'go',instance:'fixture-instance',boot_id:running?'fixture-boot':'',data_root_sha256:createHash('sha256').update(root).digest('hex'),version:'fixture',pid:running?123:0,origin:running?'http://127.0.0.1:19398':'',running,ready:running}));`;
  const files = {
    ["bin/" + command]: strToU8(source),
    "web/index.html": strToU8("<main>synthetic CLI fixture</main>"),
  };
  const bytes = zipSync(files),
    manifest = {
      protocol: 2,
      runtime: "go",
      id,
      package: "@dsh-plugin-fpl/" + id,
      name: id,
      port: 19398,
      version: "fixture",
      platforms: ["darwin-arm64", "darwin-x64"],
      executable: "bin/" + command,
      web_root: "web",
      source_revisions: {
        "fpl-core": "1".repeat(40),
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
test('native installation prepares only program bytes; account init is explicit and independent',async t=>{
 const f=await fixture(t);await f.manager.install(f.options.id);await f.manager.wait(f.options.id);
 let record=await f.manager.record(f.options.id);assert.equal(record.native.runtime,'go');
 assert.equal((await f.manager.status())[0].phase,'awaiting_initialization');
 await assert.rejects(stat(record.native.dataRoot),{code:'ENOENT'});assert.deepEqual(await f.calls(),[]);
 await assert.rejects(f.handle.start(),e=>e.code==='application_initialization_required');
 await f.manager.initialize(f.options.id);record=await f.manager.record(f.options.id);
 assert.equal(record.native.instance,'fixture-instance');assert.equal('account' in record,false);
 assert.deepEqual((await f.calls()).map(c=>c.action),['init','status']);
 await f.handle.start();await f.handle.stop();assert.equal((await f.handle.nativeStatus()).running,false);
 assert.equal((await f.calls()).filter(c=>c.action==='init').length,1);
});
test('repair preserves initialized data and never initializes or pairs again',async t=>{
 const f=await fixture(t);await f.manager.install(f.options.id);await f.manager.wait(f.options.id);await f.manager.initialize(f.options.id);
 const record=await f.manager.record(f.options.id);await writeFile(join(record.native.dataRoot,'user-content'),'retained');
 await f.handle.start();await f.manager.install(f.options.id);await f.manager.wait(f.options.id);
 assert.equal(await readFile(join(record.native.dataRoot,'user-content'),'utf8'),'retained');
 assert.equal((await f.calls()).filter(c=>c.action==='init').length,1);
 assert((await f.handle.nativeStatus()).running);await f.handle.stop();
});
test('existing unregistered data is never adopted and a missing registered root is never replaced',async t=>{
 const f=await fixture(t);await f.manager.install(f.options.id);await f.manager.wait(f.options.id);let record=await f.manager.record(f.options.id);
 await mkdir(record.native.dataRoot,{recursive:true});await writeFile(join(record.native.dataRoot,'original'),'keep');
 await assert.rejects(f.manager.initialize(f.options.id),e=>e.code==='native_existing_root');
 assert.equal(await readFile(join(record.native.dataRoot,'original'),'utf8'),'keep');assert.deepEqual(await f.calls(),[]);
 await rm(record.native.dataRoot,{recursive:true});await f.manager.initialize(f.options.id);record=await f.manager.record(f.options.id);
 await rm(record.native.dataRoot,{recursive:true});await assert.rejects(f.manager.initialize(f.options.id),e=>e.code==='native_existing_root');
 assert.equal((await f.calls()).filter(c=>c.action==='init').length,1);
});
test('uninstall waits for window save, uses provider stop and retains the account data',async t=>{
 const f=await fixture(t);await f.manager.install(f.options.id);await f.manager.wait(f.options.id);await f.manager.initialize(f.options.id);await f.handle.start();
 const record=await f.manager.record(f.options.id);await writeFile(join(record.native.dataRoot,'user-content'),'retained');
 await assert.rejects(f.manager.uninstall(f.options.id,async()=>{throw Error('unsaved');}),/unsaved/);
 assert((await f.handle.nativeStatus()).running);
 await f.manager.uninstall(f.options.id,async()=>{});
 assert.equal(await readFile(join(record.native.dataRoot,'user-content'),'utf8'),'retained');
 await assert.rejects(stat(record.directory),{code:'ENOENT'});assert.equal(await f.manager.record(f.options.id),undefined);
});
test('changed program bytes fail verification before any initialization',async t=>{
 const f=await fixture(t);await f.manager.install(f.options.id);await f.manager.wait(f.options.id);const record=await f.manager.record(f.options.id);
 await writeFile(join(record.directory,f.manifest.executable),'changed');
 await assert.rejects(f.manager.initialize(f.options.id));assert.deepEqual(await f.calls(),[]);
});
