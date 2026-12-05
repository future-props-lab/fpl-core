import { applications } from "./plugin-package-receipts.mjs";
/** Build each connector as a separate package. Service payload generation stays explicit. */
import { readFile, mkdir, writeFile } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
const workspace = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const chosen = process.argv.slice(2);
if (chosen.some((id) => !applications.includes(id)))
  throw Error("仅支持本期四个应用");
const receipts = [];
for (const application of chosen.length ? chosen : applications) {
  const directory = resolve(workspace, "repos", application);
  const metadata = JSON.parse(
    await readFile(resolve(directory, "package.json"), "utf8"),
  );
  const expected = "@dsh-plugin-fpl/dsh-" + application;
  if (metadata.name !== expected)
    throw Error("插件包身份不匹配：" + application);
  if (metadata.scripts?.["build:connector"])
    execFileSync(process.execPath, ["scripts/build-connector.mjs"], {
      cwd: directory,
      stdio: "inherit",
    });
  const output = resolve(directory, ".runtime/plugin-packages");
  await mkdir(output, { recursive: true });
  // Prepack normally packages the entire backend; this target builds only the connector.
  const result = JSON.parse(
    execFileSync(
      "npm",
      ["pack", "--ignore-scripts", "--json", "--pack-destination", output],
      {
        cwd: directory,
        encoding: "utf8",
        env: {
          ...process.env,
          npm_config_cache: resolve(workspace, ".runtime/npm-cache"),
        },
      },
    ),
  )[0];
  const names = new Set(result.files.map((file) => file.path));
  for (const required of [
    "package.json",
    "src/index.mjs",
    "src/client.mjs",
    "src/native-tools.json",
    "src/workflow.md",
    "cordis.patch.yml",
  ]) {
    if (!names.has(required)) throw Error("缺少插件文件：" + required);
  }
  if (
    [...names].some((name) =>
      /(^|\/)(plugin\.json|node_modules|\.env|\.git|\.local)(\/|$)/.test(name),
    )
  )
    throw Error("插件包包含私有状态或依赖目录");
  receipts.push({
    application,
    package: expected,
    version: metadata.version,
    artifact: resolve(output, result.filename),
    integrity: result.integrity,
    mode: "connector-only",
    servicePayload: names.has("src/runtime/service.json"),
  });
}
await mkdir(resolve(workspace, ".runtime/plugin-builds"), { recursive: true });
const receiptFile = resolve(workspace, ".runtime/plugin-builds/four-apps.json");
let combined = receipts;
if (chosen.length) {
  let previous = [];
  try {
    previous = JSON.parse(await readFile(receiptFile, "utf8"));
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
  }
  const byApp = new Map(
    previous
      .filter((row) => applications.includes(row.application))
      .map((row) => [row.application, row]),
  );
  for (const row of receipts) byApp.set(row.application, row);
  combined = applications.flatMap((application) =>
    byApp.has(application) ? [byApp.get(application)] : [],
  );
}
await writeFile(receiptFile, JSON.stringify(combined, null, 2) + "\n");
for (const receipt of receipts)
  console.log(receipt.package + " → " + receipt.artifact);
