import { execFileSync } from "node:child_process";
import { access, cp } from "node:fs/promises";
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
    for (const name of loadingFiles) {
      try {
        await access(join(brand, "loading", name));
      } catch {
        throw new Error(
          `缺少原版加载素材 ${name}，请先安装到 .runtime/assets/brand/loading/。`,
        );
      }
    }
    await access(coreBrand);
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
