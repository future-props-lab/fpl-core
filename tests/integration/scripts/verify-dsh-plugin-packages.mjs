import { readPluginReceipts } from "./plugin-package-receipts.mjs";
/** Exercise packed connector entries against an isolated host, outside provider source trees. */
import { readFile, mkdir, mkdtemp, symlink, rm } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import { tmpdir } from "node:os";
import { resolve, join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import assert from "node:assert/strict";
const workspace = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const receipts = await readPluginReceipts(
  resolve(workspace, ".runtime/plugin-builds/four-apps.json"),
);
const temporary = await mkdtemp(join(tmpdir(), "fpl-packed-connectors-"));
try {
  const coreSource = resolve(workspace, "repos/fpl-core");
  const result = JSON.parse(
    execFileSync(
      "npm",
      ["pack", "--ignore-scripts", "--json", "--pack-destination", temporary],
      {
        cwd: coreSource,
        encoding: "utf8",
        env: {
          ...process.env,
          npm_config_cache: resolve(workspace, ".runtime/npm-cache"),
        },
      },
    ),
  )[0];
  const core = join(temporary, "core");
  await mkdir(core);
  execFileSync("tar", ["-xzf", join(temporary, result.filename), "-C", core]);
  for (const receipt of receipts) {
    const root = join(temporary, receipt.application);
    await mkdir(root);
    execFileSync("tar", ["-xzf", receipt.artifact, "-C", root]);
    const modules = join(root, "package/node_modules");
    await mkdir(join(modules, "@dsh-plugin-fpl"), { recursive: true });
    await mkdir(join(modules, "@deepseek-ai"), { recursive: true });
    await symlink(
      join(core, "package"),
      join(modules, "@dsh-plugin-fpl/dsh-core"),
    );
    await symlink(
      resolve(
        workspace,
        "repos",
        receipt.application,
        "node_modules/@deepseek-ai/schemastery",
      ),
      join(modules, "@deepseek-ai/schemastery"),
    );
    const metadata = JSON.parse(
      await readFile(join(root, "package/package.json"), "utf8"),
    );
    for (const dependency of Object.keys({
      ...metadata.dependencies,
      ...metadata.peerDependencies,
    })) {
      if (
        dependency === "@dsh-plugin-fpl/dsh-core" ||
        dependency === "@deepseek-ai/schemastery"
      )
        continue;
      const target = join(modules, dependency);
      await mkdir(dirname(target), { recursive: true });
      await symlink(
        resolve(
          workspace,
          "repos",
          receipt.application,
          "node_modules",
          dependency,
        ),
        target,
      );
    }
    const plugin = await import(
      pathToFileURL(join(root, "package/src/index.mjs"))
    );
    assert.equal(plugin.name, "dsh-" + receipt.application);
    const events = [],
      cleanup = [];
    const ctx = {
      inject: () => ({ dispose() {} }),
      dshCore: {
        manageLocalService(options) {
          assert.equal(options.id, "dsh-" + receipt.application);
          assert.equal(options.keepRunningOnDispose, true);
          return {
            async start() {
              events.push("start");
            },
            async dispose() {
              events.push("detach");
            },
            async stop() {
              assert.fail("Plugin stopped application");
            },
          };
        },
        registerApplication(app) {
          assert.equal(app.id, receipt.application);
          return () => events.push("unregister");
        },
      },
    };
    for await (const dispose of plugin.apply(ctx, {
      endpoint: "http://127.0.0.1:9",
      goExecutable: join(temporary,"application"),
      goDataRoot: join(temporary,"data"),
      manageService: true,
    }))
      cleanup.push(dispose);
    for (const dispose of cleanup.reverse()) await dispose();
    assert(!events.includes("start"), "activation started application");
    assert.equal(events.at(-1), "detach");
    const { applicationRequest } = await import(
      pathToFileURL(join(root, "package/src/client.mjs"))
    );
    assert.throws(
      () =>
        applicationRequest(
          ctx,
          {},
          new URL("http://127.0.0.1:9"),
          "other-application",
          {},
          {},
          {},
        ),
      /绑定的应用/,
    );
    console.log(
      "PASS " +
        receipt.package +
        " identity / isolated import / detach / cross-app rejection",
    );
  }
} finally {
  await rm(temporary, { recursive: true, force: true });
}
