import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, writeFile, rm, readFile, realpath } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { createHash } from "node:crypto";
import { zipSync, strToU8 } from "fflate";
import { RuntimeManager } from "../lib/runtime-manager.js";

async function fixture(t) {
  const base = await realpath(await mkdtemp(join(tmpdir(), "fpl-managed-runtime-")));
  t.after(() => rm(base, { recursive: true, force: true }));
  const previous={data:process.env.DSH_FPL_DATA_ROOT,storage:process.env.DSH_FPL_STORAGE_CONFIG};
  process.env.DSH_FPL_DATA_ROOT=join(base,'data');process.env.DSH_FPL_STORAGE_CONFIG=join(base,'absent-storage.json');
  t.after(()=>{for(const [key,value] of [['DSH_FPL_DATA_ROOT',previous.data],['DSH_FPL_STORAGE_CONFIG',previous.storage]]){if(value===undefined)delete process.env[key];else process.env[key]=value;}});
  const payload = join(base, "payload"); await mkdir(payload);
  const contents = { "bin/fpl-presentation": strToU8("synthetic"), "web/index.html": strToU8("<main>fixture</main>") };
  const bytes = zipSync(contents), sha = data => createHash("sha256").update(data).digest("hex");
  const manifest = { protocol: 2, runtime: "go", id: "dsh-presentation-workshop", package: "@dsh-plugin-fpl/dsh-presentation-workshop", name: "Fixture",
    executable:"bin/fpl-presentation",web_root:"web",web_input_sha256:"a".repeat(64),source_revisions:{"fpl-core":"1".repeat(40),"presentation-workshop":"2".repeat(40)},engines:[], port: 19398, version: "0.0.1", platforms: ["darwin-arm64", "darwin-x64"],
    payload: "service.zip", sha256: sha(bytes), byte_size: bytes.length,
    expanded_size: Object.values(contents).reduce((n,b)=>n+b.length,0), files:Object.fromEntries(Object.entries(contents).map(([name,b])=>[name,sha(b)])) };
  await writeFile(join(payload, "service.zip"), bytes);
  await writeFile(join(payload, "service.json"), JSON.stringify(manifest));
  const manager = new RuntimeManager(join(base, ".runtime"));
  const handle = manager.register({ id: manifest.id, endpoint: "http://127.0.0.1:19398",
    manifest: pathToFileURL(join(payload, "service.json")) });
  t.after(() => manager.dispose());
  return { manager, handle, base, payload, manifest };
}
test("setup exists before installation and missing environments remain repairable", async t => {
  const { manager, handle } = await fixture(t);
  await assert.rejects(() => handle.start(), error => error.code === "setup_required");
  const [status] = await manager.status();
  assert.equal(status.phase, "missing"); assert.equal(status.installed, false);
  await assert.rejects(() => manager.install("unknown"), error => error.code === "service_unregistered");
  assert.throws(() => new RuntimeManager("/tmp/.local/service"), /\.local/);
});
test("a damaged payload fails before engine preparation and preserves no active record", async t => {
  const { manager, payload, base } = await fixture(t);
  await writeFile(join(payload, "service.zip"), "changed");
  await manager.install("dsh-presentation-workshop"); await manager.wait("dsh-presentation-workshop");
  const [status] = await manager.status();
  assert.equal(status.phase, "failed"); assert.equal(status.error.code, "payload_size");
  await assert.rejects(() => readFile(join(base, ".runtime/records/dsh-presentation-workshop.json")), { code: "ENOENT" });
});
test("unregistered paths and conflicting installations are rejected", async t => {
  const { manager, payload, manifest } = await fixture(t);
  await writeFile(join(payload, "service.json"), JSON.stringify({ ...manifest, id: "dsh-other" }));
  await assert.rejects(() => manager.install("dsh-presentation-workshop"), error => error.code === "service_manifest");
  assert.throws(() => manager.register({ id: "../other" }), /标识/);
});


test("application processes survive detachment and still support explicit stop", async t => {
  const {manager,handle}=await fixture(t);
  let stops=0;
  handle.stop=async()=>{stops++;};
  await handle.dispose();
  assert.equal(stops,0);
  const independent=manager.register({id:"dsh-independent",endpoint:"http://127.0.0.1:19397",
    keepRunningOnDispose:true});
  independent.stop=async()=>{stops++;};
  await manager.stop("dsh-independent");
  assert.equal(stops,1);
  await independent.dispose();
  await independent.dispose();
  assert.equal(stops,1);
});
