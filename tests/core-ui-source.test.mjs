import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";
import { resolve, join } from "node:path";
import { tmpdir } from "node:os";
import { mkdtemp, mkdir, writeFile, symlink, rm, realpath } from "node:fs/promises";
import { coreUISource } from "../packages/js/design/editor-session/build.mjs";
const core = fileURLToPath(new URL("../", import.meta.url));
const require = createRequire(new URL("../web/package.json", import.meta.url));
const { createServer } = await import(
  pathToFileURL(require.resolve("vite")).href
);
test("live Vite uses current public source exports even when an older controller supplied aliases", async (t) => {
  const product = await realpath(await mkdtemp(join(tmpdir(), "fpl-core-ui-source-")));
  t.after(() => rm(product, { recursive: true, force: true }));
  await mkdir(resolve(product, "src/shared/ui"), { recursive: true });
  await mkdir(resolve(product, "src/features/models/generation"), {
    recursive: true,
  });
  await writeFile(
    resolve(product, "src/shared/ui/CustomSelect.tsx"),
    "export const selected = true;",
  );
  await writeFile(
    resolve(product, "src/features/models/generation/modelInput.ts"),
    'export * from \"@fpl/core-ui/model-input\";',
  );
  await symlink(core, resolve(product, "core-source"), "dir");
  const server = await createServer({
    root: product,
    configFile: false,
    plugins: [coreUISource({ root: resolve(product, "core-source") })],
    resolve: {
      alias: [
        {
          find: "@fpl/core-ui/model-input",
          replacement: "/unavailable/previous-source/model-input.ts",
        },
        {
          find: "@fpl/core-ui",
          replacement: "/unavailable/previous-source/embedded.tsx",
        },
        { find: "@shared", replacement: resolve(product, "src/shared") },
      ],
    },
    server: { middlewareMode: true },
    optimizeDeps: { noDiscovery: true },
  });
  try {
    const resolver = server.environments.client.pluginContainer;
    for (const [name, path] of [
      ["@fpl/core-ui/model-input", "packages/js/core-ui/model-input.ts"],
      ["@fpl/core-ui", "web/src/embedded.tsx"],
      ["@fpl/file-picker", "packages/js/design/file-picker/src/index.tsx"],
      ["@fpl/editor-session", "packages/js/design/editor-session/src/index.ts"],
      [
        "@fpl/core-ui/files",
        "packages/js/design/file-picker/src/index.tsx",
      ],
    ]) {
      assert.equal((await resolver.resolveId(name)).id, resolve(core, path));
    }
    assert.equal(
      (await resolver.resolveId("@shared/ui/CustomSelect.tsx")).id,
      resolve(product, "src/shared/ui/CustomSelect.tsx"),
    );
    const caller = await server.transformRequest(
      "/src/features/models/generation/modelInput.ts",
    );
    assert.match(caller.code, /packages\/js\/core-ui\/model-input\.ts/);
    const module = await server.transformRequest(
      "/@fs" + resolve(core, "packages/js/core-ui/model-input.ts"),
    );
    assert.match(module.code, /export/);
  } finally {
    await server.close();
  }
});
