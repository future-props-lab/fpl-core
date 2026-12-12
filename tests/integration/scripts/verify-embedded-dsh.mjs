/** Real DSH, packed connectors, synthetic HTTP or temporary Go providers. No installed profiles. */
import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import {
  copyFile,
  mkdir,
  mkdtemp,
  readFile,
  readdir,
  realpath,
  rm,
  symlink,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { delimiter, dirname, join, resolve } from "node:path";
import { isDeepStrictEqual, promisify } from "node:util";
import { browserTools, workspaceRoot } from "./browser-dependencies.mjs";

const native = process.argv[2] === "--go";
const run = promisify(execFile);
const workspace = resolve(process.env.FPL_ACCEPTANCE_ROOT || workspaceRoot);
const manifest = resolve(
  process.env.FPL_DSH_RECEIPTS || join(workspace, ".runtime/plugin-builds/native-connectors.json"),
);
const json = async (file) => JSON.parse(await readFile(file, "utf8"));

async function findHost() {
  const candidates = process.env.FPL_DSH_BIN
    ? [process.env.FPL_DSH_BIN]
    : process.env.PATH.split(delimiter)
        .filter(Boolean)
        .map((dir) => join(dir, "dsh"));
  for (const file of candidates) {
    const bin = await realpath(file).catch(() => null);
    if (!bin) continue;
    const root = resolve(dirname(bin), "..");
    const metadata = await json(join(root, "package.json"));
    if (metadata.name !== "@deepseek-ai/dsh") break;
    return { bin, version: metadata.version, modules: join(root, "node_modules") };
  }
  throw Error("Set FPL_DSH_BIN to the installed @deepseek-ai/dsh CLI entry");
}

async function install(modules, home) {
  const expected = new Set([
    "fpl-core",
    "visual-workshop",
    "video-editor",
    "thought-workshop",
    "presentation-workshop",
    "audio-annotation",
    "galgame-workshop",
  ]);
  const rows = await json(manifest).catch(() => {
    throw Error("Prepare native-connectors.json or set FPL_DSH_RECEIPTS to a valid receipt file");
  });
  if (!Array.isArray(rows) || rows.length !== expected.size)
    throw Error("Expected packed Core and six workshops in FPL_DSH_RECEIPTS");
  const revisions = native && Object.fromEntries(rows.map((row) => [row.application, row.connector_revision]));
  const packages = [];
  for (const row of rows) {
    const id = row.application ?? row.id;
    if (!expected.delete(id) || row.package !== "@dsh-plugin-fpl/dsh-" + (id === "fpl-core" ? "core" : id))
      throw Error("Unexpected or duplicate connector identity");
    if (native) {
      const library = id === "fpl-core";
      if (row.mode !== (library ? "library" : "native-payload") || row.servicePayload !== !library)
        throw Error("Expected Core library and six native connector packages");
      if (!/^[a-f0-9]{40}$/.test(row.connector_revision) || !isDeepStrictEqual(row.go_revisions, revisions))
        throw Error("Inconsistent native connector revisions");
    }
    const raw = await readFile(resolve(dirname(manifest), row.artifact));
    const sha256 = createHash("sha256").update(raw).digest("hex");
    const valid = row.application
      ? row.integrity === "sha512-" + createHash("sha512").update(raw).digest("base64")
      : row.sha256 === sha256;
    if (!valid) throw Error("Connector integrity mismatch: " + id);
    const target = join(modules, row.package);
    await mkdir(target, { recursive: true });
    // Extract the very bytes checked above, without reopening a mutable receipt path.
    const archive = join(home, "candidate.tgz");
    await writeFile(archive, raw, { mode: 0o600 });
    await run("tar", ["-xzf", archive, "--strip-components=1", "-C", target], {
      env: { PATH: process.env.PATH, HOME: home },
    });
    const metadata = await json(join(target, "package.json"));
    if (metadata.name !== row.package || metadata.version !== row.version)
      throw Error("Packed metadata mismatch: " + id);
    const receiptType = row.application ? row.mode : "legacy-connector";
    if (!["native-payload", "library", "connector-only", "legacy-connector"].includes(receiptType))
      throw Error("Unsupported connector receipt: " + id);
    const item = { id, version: metadata.version, sha256, receiptType };
    if (native) item.revision = row.connector_revision;
    packages.push(item);
  }
  return packages;
}

async function verify(work) {
  const home = join(work, "dsh");
  const profile = join(home, "profiles/headless");
  const modules = join(profile, "node_modules");
  await mkdir(modules, { recursive: true });
  const host = await findHost();
  if (native && host.version !== "0.2.2-rc.5") throw Error("Expected DSH 0.2.2-rc.5");
  const packages = await install(modules, home);
  const linked = new Set(["@dsh-plugin-fpl"]);
  for (const root of [host.modules, join(workspace, "repos/fpl-core/node_modules")]) {
    for (const name of await readdir(root)) {
      if (name.startsWith(".") || linked.has(name)) continue;
      await symlink(join(root, name), join(modules, name));
      linked.add(name);
    }
  }
  const fixture = join(profile, "acceptance.mjs");
  await copyFile(resolve(import.meta.dirname, "../tests/integration/embedded-dsh.mjs"), fixture);
  if (native) {
    await copyFile(resolve(import.meta.dirname, "../tests/integration/embedded-go.mjs"), join(profile, "embedded-go.mjs"));
  }
  await writeFile(
    join(profile, "package.json"),
    JSON.stringify({
      name: "embedded-dsh-proof",
      private: true,
      type: "module",
      dsh: { profile: { bundles: ["@deepseek-ai/dsh-base", "@deepseek-ai/dsh-headless"] } },
    }),
  );
  await writeFile(
    join(profile, "cordis.patch.yml"),
    `- id: headless-startup
  disabled: false
- id: credentials
  disabled: false
- id: headless-runner
  disabled: true
- insert:
    - id: acceptance-connection
      name: "@deepseek-ai/dsh-client-connection"
    - id: embedded-apps-acceptance
      name: ${JSON.stringify(fixture)}
`,
  );
  const reportPath = join(work, "report.json");
  try {
    await run(process.execPath, [host.bin, "--profile", "headless"], {
      cwd: work,
      timeout: 90000,
      killSignal: "SIGKILL",
      env: {
        PATH: process.env.PATH,
        HOME: work,
        TMPDIR: work,
        DSH_HOME: home,
        DSH_TELEMETRY_MODE: "DISABLED",
        ...(native ? { FPL_HARNESS_GO: await realpath(process.argv[3]) } : {}),
        FPL_HARNESS_WORK: work,
        FPL_HARNESS_RUNTIME: join(work, "runtime"),
        FPL_HARNESS_PROFILE: profile,
        FPL_HARNESS_REPORT: reportPath,
        DSH_FPL_STORAGE_CONFIG: join(work, "absent-storage.json"),
      },
    });
  } catch {
    throw Error("Isolated DSH Host failed; check CLI and connector compatibility");
  }
  const report = await json(reportPath);
  if (!report.passed) throw Error("DSH proof failed");
  const summary = { ...report, host: "real DSH " + host.version, packages };
  if (!native && process.argv[2]) await captureReport(work, summary, process.argv[2]);
  console.log(JSON.stringify(summary));
}

/** A data report, never a substitute for a product UI screenshot. */
async function captureReport(work, report, path) {
  const browser = await browserTools().chromium.launch({
    channel: "chrome",
    headless: true,
    env: { PATH: process.env.PATH, HOME: work, TMPDIR: work },
  });
  try {
    const page = await browser.newPage({ viewport: { width: 1180, height: 660 } });
    await page.setContent(`<!doctype html><meta charset="utf-8"><style>
      body{font:18px system-ui;color:#183238;margin:46px}h1{font-size:31px}
      table{border-collapse:collapse;width:100%;text-align:left}
      th,td{border-bottom:1px solid #ccd8da;padding:13px}th{background:#e5f5f0}
      td{font:16px monospace}p{margin:25px 0;color:#24645c}
    </style>
    <h1>六工坊只读调用 · 自动验收数据报告</h1>
    <p id="source"></p>
    <table><thead><tr><th>实际调用路径</th><th>激活模式</th><th>工具返回值</th></tr></thead><tbody></tbody></table>
    <p id="detach"></p>`);
    await page.evaluate((data) => {
      document.querySelector("#source").textContent =
        data.host + " · 真实插件包与本机合成 HTTP · 此图仅展示运行数据，未截取 DSH 产品界面";
      for (const call of data.calls) {
        const row = document.querySelector("tbody").insertRow();
        const mode = data.externalServices.includes("dsh-" + call.app) ? "external" : "unknown";
        for (const text of [call.method + " " + call.path, mode, JSON.stringify(call.value)]) {
          row.insertCell().textContent = text;
        }
      }
      document.querySelector("#detach").textContent =
        "独立 Core 注册  " +
        (data.standaloneCoreRegistered ? "是" : "否") +
        "　·　插件卸载后仍在监听的合成服务  " +
        data.providersListeningAfterDetach;
    }, report);
    await page.screenshot({ path, fullPage: true });
  } finally {
    await browser.close();
  }
}

const work = await mkdtemp(join(await realpath(tmpdir()), "fpl-dsh-"));
try {
  await verify(work);
} finally {
  await rm(work, { recursive: true, force: true });
}
