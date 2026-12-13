import assert from "node:assert/strict";
import { mkdtemp, mkdir, readFile, rename, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import {
  assertBrandFiles,
  assertWorkshopLocalBrand,
  buildWorkshopWeb,
} from "../packages/js/runtime/workshop-build/build-web.mjs";
import { assertCoreLocalBrand } from "../scripts/build-local.mjs";

const applications = [
  "visual-workshop", "thought-workshop", "audio-annotation",
  "video-editor", "galgame-workshop", "presentation-workshop",
];
const loading = [
  "divergence-meter.webp", "dr-pepper.webp", "flip-phone.webp", "gel-banana.webp",
  "kurisu-run.png", "kurisu-run.webm", "kurisu-run.webp", "loading-dial.svg",
  "metal-upa.webp", "phonewave.webp", "pocket-watch.webp", "time-machine.webp",
].map((name) => `loading/${name}`);
const amadeus = [
  "amadeus/amadeus.fpllive2d", "amadeus/amadeus-poster.png", "amadeus/amadeus-stage-poster.png",
];

async function put(file, content = "synthetic fixture; no original artwork") {
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, content);
}

async function fixture(t, name = "visual-workshop") {
  const base = await mkdtemp(join(tmpdir(), "fpl-brand-"));
  t.after(() => rm(base, { recursive: true, force: true }));
  const root = join(base, name);
  const brand = join(root, ".runtime/assets/brand");
  const coreRoot = join(base, "fpl-core");
  await mkdir(join(coreRoot, ".runtime/assets/brand"), { recursive: true });
  await put(join(root, "src/icon.svg"));
  await put(join(root, "package.json"), JSON.stringify({ name: `@dsh-plugin-fpl/dsh-${name}` }));
  return { root, brand, coreRoot };
}

async function fillWorkshop(root, name) {
  const required = [`${name}-mark.png`, ...amadeus, ...loading];
  if (["visual-workshop", "galgame-workshop"].includes(name)) {
    required.push(`${name}-mark-cutout.png`);
  }
  for (const file of required) await put(join(root, ".runtime/assets/brand", file));
}

test("all six local applications require their own installed mark and avatar files", async (t) => {
  for (const name of applications) {
    await t.test(name, async (t) => {
      const { root, brand, coreRoot } = await fixture(t, name);
      await fillWorkshop(root, name);
      await assertWorkshopLocalBrand(root, { coreRoot });
      for (const missing of [`${name}-mark.png`, ...amadeus]) {
        const path = join(brand, missing);
        const previous = await readFile(path);
        await rm(path);
        await assert.rejects(assertWorkshopLocalBrand(root, { coreRoot }), (error) => {
          assert.match(error.message, /本机品牌资源缺失或不可读/);
          assert.ok(error.message.includes(path));
          return true;
        });
        await put(path, previous);
      }
    });
  }
});

test("only visual and galgame require the existing cutout originals", async (t) => {
  for (const name of ["visual-workshop", "galgame-workshop"]) {
    const { root, brand, coreRoot } = await fixture(t, name);
    await fillWorkshop(root, name);
    const path = join(brand, `${name}-mark-cutout.png`);
    await rm(path);
    await assert.rejects(assertWorkshopLocalBrand(root, { coreRoot }), (error) => error.message.includes(path));
  }
});

test("renamed independent checkouts use their declared application identity", async (t) => {
  const { root, coreRoot } = await fixture(t, "visual-workshop");
  await fillWorkshop(root, "visual-workshop");
  const renamed = join(dirname(root), "my-checkout");
  await rename(root, renamed);
  await assertWorkshopLocalBrand(renamed, { coreRoot });
});

test("invalid or absent manifests fail before old output is cleared", async (t) => {
  const { root } = await fixture(t);
  await fillWorkshop(root, "visual-workshop");
  const oldOutput = join(root, ".runtime/web/keep.txt");
  await put(oldOutput, "previous output");
  const manifest = join(root, "package.json");
  for (const content of [JSON.stringify({ name: "my-unrelated-package" }), "not JSON", null]) {
    if (content === null) await rm(manifest);
    else await put(manifest, content);
    await assert.rejects(buildWorkshopWeb(root, { local: true }), (error) => {
      assert.match(error.message, /无法从工坊清单识别正式应用/);
      assert.ok(error.message.includes(manifest));
      return true;
    });
    assert.equal(await readFile(oldOutput, "utf8"), "previous output");
  }
});

test("a file cannot masquerade as the Core brand directory", async (t) => {
  const { root, coreRoot } = await fixture(t);
  await fillWorkshop(root, "visual-workshop");
  const coreBrand = join(coreRoot, ".runtime/assets/brand");
  await rm(coreBrand, { recursive: true });
  await put(coreBrand, "not a directory");
  await assert.rejects(assertWorkshopLocalBrand(root, { coreRoot }), (error) => {
    assert.match(error.message, /本机 Core 品牌目录/);
    assert.ok(error.message.includes(coreBrand));
    return true;
  });
});

test("directories and empty files cannot masquerade as installed originals", async (t) => {
  const { brand } = await fixture(t);
  const path = join(brand, "mark.png");
  await mkdir(path, { recursive: true });
  await assert.rejects(assertBrandFiles(brand, ["mark.png"]), /本机品牌资源缺失或不可读/);
  await rm(path, { recursive: true });
  await put(path, "");
  await assert.rejects(assertBrandFiles(brand, ["mark.png"]), /本机品牌资源缺失或不可读/);
});

test("missing local artwork fails before compiler or output-clearing commands", async (t) => {
  const { root } = await fixture(t);
  const oldOutput = join(root, ".runtime/web/keep.txt");
  await put(oldOutput, "previous successful output");
  const called = join(root, "called.txt");
  for (const path of ["typescript/bin/tsc", "vite/bin/vite.js"]) {
    await put(join(root, "web/node_modules", path),
      `require('node:fs').writeFileSync(${JSON.stringify(called)}, 'must not run');`);
  }
  await assert.rejects(buildWorkshopWeb(root, { local: true }), /visual-workshop-mark\.png/);
  assert.equal(await readFile(oldOutput, "utf8"), "previous successful output");
  await assert.rejects(readFile(called), { code: "ENOENT" });
});

test("portable builds neither require nor copy private artwork", async (t) => {
  const { root, brand } = await fixture(t);
  await put(join(root, "package.json"), "not used in portable brand selection");
  // An incomplete private brand tree must be irrelevant in portable mode.
  await put(join(brand, "private-original.txt"), "private artwork must not ship");
  const record = join(root, "commands.txt");
  for (const path of ["typescript/bin/tsc", "vite/bin/vite.js"]) {
    await put(join(root, "web/node_modules", path),
      `require('node:fs').appendFileSync(${JSON.stringify(record)}, ` +
      `JSON.stringify({argv:process.argv.slice(2),local:process.env.DSH_FPL_INCLUDE_LOCAL_BRAND})+'\\n');`);
  }
  await buildWorkshopWeb(root);
  const commands = (await readFile(record, "utf8")).trim().split("\n").map(JSON.parse);
  assert.deepEqual(commands.map((entry) => entry.argv), [["--noEmit"], ["build"]]);
  assert.equal(commands[1].local, "0");
  await assert.rejects(readFile(join(root, ".runtime/web/brand/private-original.txt")), { code: "ENOENT" });
  await assert.rejects(readFile(join(root, ".runtime/web/core-assets/brand/brand-mark.png")), { code: "ENOENT" });
  assert.equal(await readFile(join(root, ".runtime/web/app-icon.svg"), "utf8"), "synthetic fixture; no original artwork");
});

test("Core local preflight requires each of the three original avatar files", async (t) => {
  const { coreRoot } = await fixture(t);
  const brand = join(coreRoot, ".runtime/assets/brand");
  for (const path of ["brand-mark.png", "icon.webp", "home/kurisu-idle.png", "home/kurisu-idle.webm", ...loading, ...amadeus]) {
    await put(join(brand, path));
  }
  await assertCoreLocalBrand(coreRoot);
  for (const missing of amadeus) {
    const path = join(brand, missing);
    await rm(path);
    await assert.rejects(assertCoreLocalBrand(coreRoot), (error) => error.message.includes(path));
    await put(path);
  }
});
