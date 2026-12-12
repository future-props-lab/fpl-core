import test from "node:test";
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { readFile } from "node:fs/promises";
import { build } from "esbuild";

test("workshop entry composes the host layout without bundling an assistant or a provider", async () => {
  const folder = resolve(import.meta.dirname, "../packages/js/design/assistant-runtime");
  const manifest = JSON.parse(await readFile(resolve(folder, "package.json"), "utf8"));
  const result = await build({
    entryPoints: [resolve(folder, manifest.exports["./workshop-entry"])],
    bundle: true, write: false, metafile: true, platform: "browser", format: "esm", packages: "external",
  });
  const [entry] = Object.values(result.metafile.outputs);
  assert.deepEqual(entry.exports.sort(), ["WorkshopAssistant", "createAssistantButton"]);
  for (const input of Object.keys(result.metafile.inputs)) {
    assert.match(input, /assistant-runtime[\\/](?:WorkshopEntry\.tsx|events\.ts)$/);
  }
  const peers = new Set(entry.imports.map(({ path }) => path === "react/jsx-runtime" ? "react" : path));
  assert.deepEqual(peers, new Set(["react", "lucide-react", "@fpl/navigation"]));
  for (const dependency of peers) assert.ok(manifest.peerDependencies[dependency]);
});

test("the page bridge is a pure entry without React, UI, network or platform imports", async () => {
  const result = await build({
    entryPoints: [resolve(import.meta.dirname, "../packages/js/design/assistant-runtime/pageBridge.ts")],
    bundle: true, write: false, metafile: true, platform: "browser", format: "esm",
  });
  assert.equal(Object.keys(result.metafile.inputs).length, 1);
  assert.ok(Object.keys(result.metafile.inputs)[0].endsWith("/pageBridge.ts"));
  assert.deepEqual(result.metafile.outputs[Object.keys(result.metafile.outputs)[0]].imports, []);
  const { createPageBridge } = await import("data:text/javascript;base64," + Buffer.from(result.outputFiles[0].text).toString("base64"));
  const a = createPageBridge("synthetic-owner", () => {}, () => ({ windowId: 1 }));
  await a.publishAmadeusContext({ userId: "other", accountId: "other", windowId: 8 });
  const [context] = await a.amadeusContexts();
  assert.equal(context.userId, "synthetic-owner");
  assert.equal(context.accountId, "synthetic-owner");
  assert.equal(context.windowId, 1);
});
