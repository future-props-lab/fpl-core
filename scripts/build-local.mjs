import { spawnSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { assertBrandFiles } from "../packages/js/runtime/workshop-build/build-web.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
export async function assertCoreLocalBrand(root) {
  await assertBrandFiles(resolve(root, ".runtime/assets/brand"), [
    "brand-mark.png",
    "icon.webp",
    "amadeus/amadeus.fpllive2d",
    "amadeus/amadeus-poster.png",
    "amadeus/amadeus-stage-poster.png",
    "home/kurisu-idle.png",
    "home/kurisu-idle.webm",
    "loading/divergence-meter.webp",
    "loading/dr-pepper.webp",
    "loading/flip-phone.webp",
    "loading/gel-banana.webp",
    "loading/kurisu-run.png",
    "loading/kurisu-run.webm",
    "loading/kurisu-run.webp",
    "loading/loading-dial.svg",
    "loading/metal-upa.webp",
    "loading/phonewave.webp",
    "loading/pocket-watch.webp",
    "loading/time-machine.webp",
  ]);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    await assertCoreLocalBrand(root);
  } catch (error) {
    process.stderr.write(error.message + "\n");
    process.exit(1);
  }
  const result = spawnSync("pnpm", ["build"], {
    cwd: root,
    env: { ...process.env, DSH_FPL_INCLUDE_LOCAL_BRAND: "1" },
    stdio: "inherit",
  });
  if (result.error) process.stderr.write("无法运行 pnpm，请检查本机安装。\n");
  process.exit(result.status ?? 1);
}
