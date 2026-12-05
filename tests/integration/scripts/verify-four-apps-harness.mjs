import { readPluginReceipts } from "./plugin-package-receipts.mjs";
import { nativeInstallBrowser } from "./native-install-browser.mjs";
import { createHash, randomUUID } from "node:crypto";
/** Isolated actual Harness acceptance using current tarballs and the cached exact host. */
import {
  mkdir,
  readFile,
  writeFile,
  symlink,
  readdir,
  rm,
} from "node:fs/promises";
import { spawn, execFileSync, execFile } from "node:child_process";
import { promisify } from "node:util";
import { resolve, join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const version = process.env.FPL_HARNESS_VERSION || "0.2.2-rc.5";
if (!["0.2.2-rc.1", "0.2.2-rc.5"].includes(version))
  throw Error("Unsupported Harness acceptance version");
const migration = process.env.FPL_HARNESS_SCENARIO === "migration";
const native = process.env.FPL_HARNESS_SCENARIO === "native";
const nativeDemand = process.env.FPL_HARNESS_SCENARIO === "native-demand";
const nativeAssembled =
  process.env.FPL_HARNESS_SCENARIO === "native-assembled" || nativeDemand;
const nativeCore = process.env.FPL_HARNESS_SCENARIO === "native-core";
const nativeManaged = process.env.FPL_HARNESS_SCENARIO === "native-managed";
const suffix =
  (nativeManaged
    ? "-native-managed"
    : migration
      ? "-migration"
      : nativeDemand
        ? "-native-demand"
        : native
          ? "-native"
          : nativeAssembled
            ? "-native-assembled"
            : nativeCore
              ? "-native-core"
              : "") + (version === "0.2.2-rc.5" ? "" : "-" + version);
const home = resolve(
    root,
    ".runtime/four-apps-harness" +
      suffix +
      (nativeManaged ? "-" + randomUUID() : ""),
  ),
  profile = join(home, "profiles/headless"),
  work = resolve(root, ".local/four-apps/harness" + suffix);
await mkdir(profile, { recursive: true });
await mkdir(work, { recursive: true });
const installed = resolve(
  root,
  version === "0.2.2-rc.1"
    ? ".runtime/plugin-managed-setup/desktop-runtime-" +
        version +
        "/dsh/node_modules"
    : ".runtime/plugin-managed-setup/host-" +
        version +
        "/profiles/acceptance/node_modules",
);
const metadata = JSON.parse(
  await readFile(join(installed, "@deepseek-ai/dsh/package.json"), "utf8"),
);
if (metadata.version !== version)
  throw Error("Harness version differs from acceptance target");
const modules = join(profile, "node_modules");
await mkdir(modules, { recursive: true });
for (const name of await readdir(installed)) {
  if (name === "@dsh-plugin-fpl" || name.startsWith(".")) continue;
  try {
    await symlink(join(installed, name), join(modules, name));
  } catch (e) {
    if (e.code !== "EEXIST") throw e;
  }
}
await mkdir(join(modules, "@dsh-plugin-fpl"), { recursive: true });
const rows = await readPluginReceipts(
  resolve(
    root,
    nativeManaged
      ? ".runtime/plugin-builds/native-four-apps.json"
      : ".runtime/plugin-builds/four-apps.json",
  ),
);
const nativeCorePackage = nativeManaged
  ? JSON.parse(
      await readFile(
        resolve(root, ".runtime/plugin-builds/native-connectors.json"),
        "utf8",
      ),
    ).find((row) => row.application === "fpl-core")
  : null;
if (
  nativeManaged &&
  (!nativeCorePackage ||
    "sha512-" +
      createHash("sha512")
        .update(await readFile(nativeCorePackage.artifact))
        .digest("base64") !==
      nativeCorePackage.integrity)
)
  throw Error("Native Core artifact integrity differs");
const coreDir = resolve(root, "repos/fpl-core");
const packed = nativeCorePackage
  ? {
      name: nativeCorePackage.package,
      version: nativeCorePackage.version,
      integrity: nativeCorePackage.integrity,
    }
  : JSON.parse(
      execFileSync(
        "npm",
        ["pack", "--ignore-scripts", "--json", "--pack-destination", work],
        {
          cwd: coreDir,
          encoding: "utf8",
          env: {
            ...process.env,
            npm_config_cache: resolve(root, ".runtime/npm-cache"),
          },
        },
      ),
    )[0];
for (const row of [
  {
    package: "@dsh-plugin-fpl/dsh-core",
    artifact: nativeCorePackage
      ? nativeCorePackage.artifact
      : join(work, packed.filename),
  },
  ...rows,
]) {
  const directory = join(modules, row.package);
  await rm(directory, { recursive: true, force: true });
  await mkdir(directory, { recursive: true });
  execFileSync("tar", [
    "-xzf",
    row.artifact,
    "--strip-components=1",
    "-C",
    directory,
  ]);
}
const fixture = join(profile, "acceptance.mjs");
await writeFile(
  fixture,
  await readFile(
    resolve(
      root,
      "tests/integration/four-app-host",
      nativeManaged
        ? "native-managed.mjs"
        : migration
          ? "visual-migration.mjs"
          : native
            ? "native.mjs"
            : nativeAssembled
              ? "native-assembled.mjs"
              : nativeCore
                ? "native-core.mjs"
                : "index.mjs",
    ),
  ),
);
await writeFile(
  join(profile, "package.json"),
  JSON.stringify({
    name: "fpl-four-apps-isolated",
    private: true,
    type: "module",
    dsh: {
      profile: {
        bundles: ["@deepseek-ai/dsh-base", "@deepseek-ai/dsh-headless"],
      },
    },
  }),
);
await writeFile(
  join(profile, "cordis.patch.yml"),
  '- id: headless-startup\n  disabled: false\n- id: credentials\n  disabled: false\n- id: headless-runner\n  disabled: true\n- insert:\n    - id: acceptance-connection\n      name: \"@deepseek-ai/dsh-client-connection\"\n    - id: four-app-acceptance\n      name: ' +
    JSON.stringify(fixture) +
    "\n",
);
const report = join(work, "report.json");
await rm(report, { force: true });
const progress = join(work, "private-host-progress.json"),
  reply = join(work, "private-browser-reply.json");
if (nativeManaged) {
  await rm(progress, { force: true });
  await rm(reply, { force: true });
  await rm(join(work, "private-native-controls.json"), { force: true });
  await rm(join(work, "browser"), { recursive: true, force: true });
}
const child = spawn(
  process.execPath,
  [join(installed, "@deepseek-ai/dsh/lib/bin.js"), "--profile", "headless"],
  {
    cwd: root,
    env: {
      ...process.env,
      DSH_HOME: home,
      FPL_HARNESS_PROFILE: profile,
      FPL_HARNESS_WORK: work,
      FPL_HARNESS_REPORT: report,
      FPL_NATIVE_ON_DEMAND: nativeDemand ? "1" : "0",
      DSH_FPL_STORAGE_CONFIG: join(work, "absent-storage.json"),
      ...(nativeManaged
        ? {
            DSH_FPL_DATA_ROOT: join(home, "native-data"),
            FPL_NATIVE_HOST_PROGRESS: progress,
            FPL_NATIVE_BROWSER_REPLY: reply,
          }
        : {}),
    },
    stdio: ["ignore", "pipe", "pipe"],
  },
);
let log = "";
child.stdout.on("data", (d) => {
  log += d;
});
child.stderr.on("data", (d) => {
  log += d;
});
const browserWork = nativeManaged
  ? nativeInstallBrowser({
      progress,
      reply,
      output: join(work, "browser"),
    }).then(
      () => null,
      (error) => error,
    )
  : Promise.resolve(null);
const timer = setTimeout(
  () => child.kill("SIGTERM"),
  nativeManaged ? 360000 : 60000,
);
const code = await new Promise((r) => child.once("exit", r));
clearTimeout(timer);
if (nativeManaged && code !== 0)
  await writeFile(progress, JSON.stringify({ phase: "failed" }), {
    mode: 0o600,
  });
const browserError = await browserWork;
if (nativeManaged) {
  const controls = await readFile(
    join(work, "private-native-controls.json"),
    "utf8",
  ).then(JSON.parse, () => []);
  for (const control of controls.reverse()) {
    if (
      !control.executable.startsWith(
        join(profile, "core-runtime/services") + "/",
      ) ||
      !control.dataRoot.startsWith(join(home, "native-data") + "/")
    )
      throw Error("Native fixture cleanup scope differs");
    await promisify(execFile)(
      control.executable,
      ["stop", "--data-root", control.dataRoot],
      { env: { ...process.env, ...control.environment }, timeout: 50000 },
    );
  }
}
await writeFile(join(work, "host.log"), log);
let result;
try {
  result = JSON.parse(await readFile(report, "utf8"));
} catch {
  throw Error("Harness report missing; inspect " + join(work, "host.log"));
}
result.packages = {
  core: {
    package: packed.name,
    version: packed.version,
    integrity: packed.integrity,
  },
  applications: rows.map(
    ({ application, package: name, version, integrity }) => ({
      application,
      package: name,
      version,
      integrity,
    }),
  ),
};
await writeFile(report, JSON.stringify(result, null, 2));
if (code !== 0 || !result.passed || browserError)
  throw Error(result.error || browserError?.message || "Harness failed");
console.log(
  JSON.stringify({
    passed: true,
    report,
    host: metadata.version,
    applications: rows.map((r) => r.application),
  }),
);
