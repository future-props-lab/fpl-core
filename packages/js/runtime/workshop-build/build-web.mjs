import { execFileSync } from "node:child_process";
import { access, cp, stat } from "node:fs/promises";
import { constants } from "node:fs";
import { isAbsolute, join, resolve } from "node:path";
import { assertWorkshopCoreUISnapshot } from "./core-ui-snapshot.mjs";

// The selected provider can be a Git checkout or an unpacked source archive.
const core = resolve(import.meta.dirname, "../../../..");
const loadingFiles = [
  "divergence-meter.webp",
  "dr-pepper.webp",
  "flip-phone.webp",
  "gel-banana.webp",
  "kurisu-run.png",
  "kurisu-run.webm",
  "kurisu-run.webp",
  "loading-dial.svg",
  "metal-upa.webp",
  "phonewave.webp",
  "pocket-watch.webp",
  "time-machine.webp",
];

/** Validate installed originals before any build process can clear old output. */
export async function assertBrandFiles(brand, names) {
  for (const name of names) {
    const file = resolve(brand, name);
    try {
      const info = await stat(file);
      if (!info.isFile() || info.size === 0) throw new Error("不是非空文件");
      await access(file, constants.R_OK);
    } catch (cause) {
      throw new Error(
        `本机品牌资源缺失或不可读：${file}。请安装既有原件；通用构建使用 pnpm build。`,
        { cause },
      );
    }
  }
}

export async function assertWorkshopLocalBrand(root, { coreRoot = core, brand } = {}) {
  if (!brand || typeof brand.mark !== "string" || !Array.isArray(brand.requiredFiles ?? [])) {
    throw new Error("本机品牌构建需要宿主声明 brand.mark 与可选 requiredFiles。");
  }
  const declared = [brand.mark, ...(brand.requiredFiles ?? [])];
  for (const name of declared) {
    if (typeof name !== "string" || isAbsolute(name) || name.includes("\\") ||
        name.split("/").some((part) => !part || part === "." || part === "..")) {
      throw new Error("本机品牌声明必须是品牌目录内的相对文件路径。");
    }
  }
  const names = [
    ...declared,
    "amadeus/amadeus.fpllive2d",
    "amadeus/amadeus-poster.png",
    "amadeus/amadeus-stage-poster.png",
    ...loadingFiles.map((name) => `loading/${name}`),
  ];
  await assertBrandFiles(resolve(root, ".runtime/assets/brand"), names);
  const coreBrand = resolve(coreRoot, ".runtime/assets/brand");
  try {
    if (!(await stat(coreBrand)).isDirectory()) throw new Error("不是目录");
    await access(coreBrand, constants.R_OK);
  } catch (cause) {
    throw new Error(`缺少或无法读取本机 Core 品牌目录：${coreBrand}。`, { cause });
  }
}

export async function buildWorkshopWeb(root, { local = false, brand } = {}) {
  const web = resolve(root, "web");
  const output = resolve(root, ".runtime/web");
  const icon = resolve(root, "src/icon.svg");
  const providers = join(core, "web/public/providers");
  const brandDirectory = resolve(root, ".runtime/assets/brand");
  const coreBrand = join(core, ".runtime/assets/brand");

  // Check mandatory inputs before Vite clears the previous output.
  await access(icon);
  await access(providers);
  if (local) {
    await assertWorkshopLocalBrand(root, { brand });
  }
  const snapshot = await assertWorkshopCoreUISnapshot(root);
  if (snapshot) console.log(`[workshop-build] @fpl/core-ui file snapshot ${snapshot.sha256} (${snapshot.files} files)`);

  const options = { cwd: web, stdio: "inherit" };
  execFileSync(
    process.execPath,
    [join(web, "node_modules/typescript/bin/tsc"), "--noEmit"],
    options,
  );
  execFileSync(
    process.execPath,
    [join(web, "node_modules/vite/bin/vite.js"), "build"],
    {
      ...options,
      env: { ...process.env, DSH_FPL_INCLUDE_LOCAL_BRAND: local ? "1" : "0" },
    },
  );

  if (local) {
    await cp(brandDirectory, join(output, "brand"), { recursive: true });
    await cp(coreBrand, join(output, "core-assets/brand"), { recursive: true });
  }
  for (const path of ["providers", "core-assets/providers"]) {
    await cp(providers, join(output, path), { recursive: true });
  }
  await cp(icon, join(output, "app-icon.svg"));
}
