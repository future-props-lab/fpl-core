import { createHash } from "node:crypto";
import { lstat, readdir, readFile } from "node:fs/promises";
import { join, resolve } from "node:path";

async function packageFiles(root, names) {
  const files = new Map();
  async function visit(name) {
    // These never enter npm packages. Symlinks are likewise not package files.
    if (name.split("/").some((part) => [".DS_Store", ".git", "node_modules"].includes(part))) return;
    const path = join(root, name);
    let info;
    try {
      info = await lstat(path);
    } catch (error) {
      if (error.code === "ENOENT") return;
      throw error;
    }
    if (info.isDirectory()) {
      for (const child of (await readdir(path)).sort()) await visit(`${name}/${child}`);
    } else if (info.isFile()) {
      files.set(name, createHash("sha256").update(await readFile(path)).digest("hex"));
    }
  }
  for (const name of names) await visit(name);
  return files;
}

/** Check the installed file: snapshot, without installing or changing build inputs. */
export async function assertWorkshopCoreUISnapshot(root) {
  const web = resolve(root, "web");
  let manifest;
  try {
    manifest = JSON.parse(await readFile(join(web, "package.json"), "utf8"));
  } catch (error) {
    if (error.code === "ENOENT") return;
    throw error;
  }
  const dependency = manifest.dependencies?.["@fpl/core-ui"] ??
    manifest.devDependencies?.["@fpl/core-ui"];
  // Registry/tarball consumers have no mutable local source snapshot to compare.
  if (!dependency?.startsWith("file:") || /\.(?:tgz|tar\.gz)$/.test(dependency)) return;

  const source = resolve(web, dependency.slice(5));
  const installed = join(web, "node_modules/@fpl/core-ui");
  const specification = JSON.parse(await readFile(join(source, "package.json"), "utf8"));
  const names = ["package.json", ...(specification.files ?? [])];
  // Core UI owns this literal file list. Do not silently approximate npm globs.
  if (names.some((name) => typeof name !== "string" || /[!*?\[\]\\]/.test(name) ||
      name.startsWith("/") || name.split("/").some((part) => !part || part === "." || part === ".."))) {
    throw new Error("Core UI 快照检查需要 package.json files 使用包内字面路径。");
  }
  const [expected, actual] = await Promise.all([
    packageFiles(source, names), packageFiles(installed, names),
  ]);
  const differing = [...new Set([...expected.keys(), ...actual.keys()])]
    .sort().filter((name) => expected.get(name) !== actual.get(name));
  if (!expected.has("dist/files.js") || differing.length) {
    throw new Error(
      `@fpl/core-ui 本地文件依赖快照未就绪或已过期：${differing.slice(0, 5).join(", ") || "缺少 dist/files.js"}。` +
      `先构建所选 Core UI，再在 ${web} 执行 pnpm install --offline --frozen-lockfile --force；` +
      "完整安装仍使用 scripts/setup.py。构建未修改依赖或旧产物。",
    );
  }
  const sha256 = createHash("sha256").update(JSON.stringify([...expected])).digest("hex");
  return { source, installed, files: expected.size, sha256 };
}
