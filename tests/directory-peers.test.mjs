import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
  copyFile,
  mkdir,
  mkdtemp,
  rm,
  symlink,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

for (const version of ["0.1.0", "0.2.0"]) {
  test(`pnpm checks the selected Core directory version ${version} against ^0.1.0`, async (t) => {
    const root = await mkdtemp(join(tmpdir(), "core-peer-"));
    t.after(() => rm(root, { recursive: true, force: true }));
    const web = join(root, "web");
    const js = join(root, "core/packages/js");
    const path = "../.runtime/core-source/packages/js";
    await mkdir(web);
    await mkdir(join(root, ".runtime"));
    await symlink("../core", join(root, ".runtime/core-source"), "dir");
    await mkdir(join(js, "design/provider"), { recursive: true });
    await mkdir(join(js, "consumer"));
    await copyFile(
      new URL("../packages/js/pnpmfile.cjs", import.meta.url),
      join(js, "pnpmfile.cjs"),
    );
    await writeFile(
      join(js, "design/provider/package.json"),
      JSON.stringify({ name: "@fpl/provider", version }),
    );
    await writeFile(
      join(js, "consumer/package.json"),
      JSON.stringify({
        name: "@fpl/consumer",
        version: "1.0.0",
        peerDependencies: { "@fpl/provider": "^0.1.0" },
      }),
    );
    await writeFile(
      join(web, "package.json"),
      JSON.stringify({
        name: "app",
        private: true,
        dependencies: {
          "@fpl/provider": `file:${path}/design/provider`,
          "@fpl/consumer": `file:${path}/consumer`,
        },
      }),
    );
    await writeFile(
      join(web, "pnpm-workspace.yaml"),
      `packages: []\npnpmfile: ${path}/pnpmfile.cjs\n`,
    );
    const run = (...args) =>
      spawnSync("pnpm", args, { cwd: web, encoding: "utf8" });
    for (const option of ["--lockfile-only", "--frozen-lockfile"]) {
      const result = run(
        "install",
        option,
        "--ignore-scripts",
        "--offline",
        "--store-dir",
        join(root, "store"),
      );
      assert.equal(result.status, 0, result.stderr + result.stdout);
    }
    const check = run("peers", "check", "--json");
    if (version === "0.1.0") {
      assert.equal(check.status, 0, check.stderr + check.stdout);
    } else {
      assert.equal(check.status, 1);
      const [issue] = JSON.parse(check.stdout)["."].bad["@fpl/provider"];
      assert.equal(issue.foundVersion, version);
      assert.equal(issue.wantedRange, "^0.1.0");
    }
  });
}
