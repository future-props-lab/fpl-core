import { execFileSync } from "node:child_process";
import { access, cp, readFile, stat } from "node:fs/promises";
import { constants } from "node:fs";
import { join, resolve } from "node:path";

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

export async function assertWorkshopLocalBrand(root, { coreRoot = core } = {}) {
  const manifest = resolve(root, "package.json");
  let application;
  try {
    const { name } = JSON.parse(await readFile(manifest, "utf8"));
    const applications = [
      "visual-workshop", "thought-workshop", "audio-annotation",
      "video-editor", "galgame-workshop", "presentation-workshop",
    ];
    application = applications.find((id) => name === `@dsh-plugin-fpl/dsh-${id}`);
    if (!application) throw new Error("非正式工坊包名");
  } catch (cause) {
    throw new Error(`无法从工坊清单识别正式应用：${manifest}。请核对 package.json.name。`, { cause });
  }
  const names = [
    `${application}-mark.png`,
    "amadeus/amadeus.fpllive2d",
    "amadeus/amadeus-poster.png",
    "amadeus/amadeus-stage-poster.png",
    ...loadingFiles.map((name) => `loading/${name}`),
  ];
  if (["visual-workshop", "galgame-workshop"].includes(application)) {
    names.push(`${application}-mark-cutout.png`);
  }
  await assertBrandFiles(resolve(root, ".runtime/assets/brand"), names);
  const coreBrand = resolve(coreRoot, ".runtime/assets/brand");
  try {
    if (!(await stat(coreBrand)).isDirectory()) throw new Error("不是目录");
    await access(coreBrand, constants.R_OK);
  } catch (cause) {
    throw new Error(`缺少或无法读取本机 Core 品牌目录：${coreBrand}。`, { cause });
  }
}

export async function buildWorkshopWeb(root, { local = false } = {}) {
  const web = resolve(root, "web");
  const output = resolve(root, ".runtime/web");
  const icon = resolve(root, "src/icon.svg");
  const providers = join(core, "web/public/providers");
  const brand = resolve(root, ".runtime/assets/brand");
  const coreBrand = join(core, ".runtime/assets/brand");

  // Check mandatory inputs before Vite clears the previous output.
  await access(icon);
  await access(providers);
  if (local) {
    await assertWorkshopLocalBrand(root);
  }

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
    await cp(brand, join(output, "brand"), { recursive: true });
    await cp(coreBrand, join(output, "core-assets/brand"), { recursive: true });
  }
  for (const path of ["providers", "core-assets/providers"]) {
    await cp(providers, join(output, path), { recursive: true });
  }
  await cp(icon, join(output, "app-icon.svg"));
}
