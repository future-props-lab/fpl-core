/** Real Chrome on the selected Go fixture, using only synthetic files. */
import { resolve } from "node:path";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import assert from "node:assert/strict";
import { browserTools } from "./browser-dependencies.mjs";
import { saveBrowserTrace } from "./browser-trace.mjs";
import { exerciseProject } from "./file-browser-project.mjs";
import { seedFiles } from "./file-browser-inputs.mjs";

const [manifest, product, evidence] = process.argv.slice(2);
const fixture = JSON.parse(await readFile(manifest, "utf8"))[product];
const { origin, cookies } = fixture;
assert(/^http:\/\/127\.0\.0\.1:\d+$/.test(origin), "Requires local browser fixture");
const { chromium, expect: base } = browserTools();
const expect = base.configure({ timeout: 18000 });
await mkdir(evidence, { recursive: true });
const browser = await chromium.launch({ channel: "chrome", headless: true });
let context,
  page,
  tracing = false;
try {
  context = await browser.newContext({
    viewport: { width: 1440, height: 960 },
    reducedMotion: "reduce",
  });
  await context.addCookies(
    Object.entries(cookies).map(([name, value]) => ({
      name,
      value,
      url: origin,
    })),
  );

  page = await context.newPage();
  page.setDefaultTimeout(18000);
  const seed = await seedFiles({ page, context, fixture, product });
  const { get, nativeFiles } = seed;
  const steps = [];
  const record = (title) => {
    steps.push({ title, at: new Date().toISOString() });
  };

  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await context.tracing.start({
    screenshots: true,
    snapshots: true,
  });
  tracing = true;
  const browserRoot = page.locator(".shared-file-browser").first();
  await page.goto(origin + "/core/files");
  await expect(
    page.getByRole("heading", { name: "文件管理", exact: true }),
  ).toBeVisible();
  await expect(browserRoot.locator(".file-asset-item")).toHaveCount(
    21 + (product === "audio-annotation" ? 1 : 0),
  );
  await expect(page.getByText("关联目标项目", { exact: true })).toHaveCount(0);
  await expect(page.getByText("管理文件夹与归档", { exact: true })).toHaveCount(
    0,
  );
  await expect(browserRoot.locator(".file-items.grid")).toBeVisible();
  await expect
    .poll(
      () =>
        browserRoot
          .locator(".file-item-preview img")
          .evaluateAll(
            (images) =>
              images.filter((image) => image.complete && image.naturalWidth > 0)
                .length,
          ),
      { timeout: 30000 },
    )
    .toBeGreaterThan(10);
  const bounds = await browserRoot
    .locator(".file-browser-controls")
    .boundingBox();
  assert(bounds.height < 140, "toolbar unexpectedly tall");
  assert(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
    "1440px horizontal overflow",
  );
  record("打开含真实素材的文件管理，验证缩略图与旧版工具栏密度");
  await page.screenshot({ path: resolve(evidence, "files-light.png") });
  await page.getByRole("button", { name: "新建文件夹", exact: true }).click();
  let dialog = page.getByRole("dialog", { name: "新建文件夹", exact: true });
  await dialog.getByLabel("名称", { exact: true }).fill("Storyboard");
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "打开文件夹 Storyboard", exact: true }),
  ).toBeVisible();
  const folders = (await get("/v1/file-folders")).items;
  const folder = folders.find((x) => x.name === "Storyboard");
  assert(folder);
  const file = nativeFiles[0];
  const row = browserRoot.locator(`[data-file-key="application::${file.id}"]`);
  await row.locator("summary").click();
  await row.getByRole("menuitem", { name: "重命名", exact: true }).click();
  dialog = page.getByRole("dialog", { name: "重命名", exact: true });
  await dialog.getByLabel("名称", { exact: true }).fill("Opening shot");
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(row.getByText("Opening shot", { exact: true })).toBeVisible();
  await row.locator("summary").click();
  await row.getByRole("menuitem", { name: "移动到…", exact: true }).click();
  dialog = page.getByRole("dialog", { name: "移动到文件夹", exact: true });
  await dialog.getByRole("button", { name: "目标文件夹", exact: true }).click();
  const foldersDialog = page.getByRole("dialog", {
    name: "选择目标文件夹",
    exact: true,
  });
  await foldersDialog
    .getByRole("radio", { name: folder.name, exact: true })
    .check();
  await foldersDialog
    .getByRole("button", { name: "确认选择", exact: true })
    .click();
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await page
    .getByRole("button", { name: "打开文件夹 Storyboard", exact: true })
    .click();
  await expect(
    browserRoot.getByText("Opening shot", { exact: true }),
  ).toBeVisible();
  await page.getByLabel("选择要上传的文件", { exact: true }).setInputFiles({
    name: "nested.png",
    mimeType: "image/png",
    buffer: seed.png,
  });
  await expect(browserRoot.getByText("nested", { exact: true })).toBeVisible();
  await page.screenshot({ path: resolve(evidence, "folder.png") });
  record("在同一文件页新建目录、重命名、移动和上传文件");
  await page.getByRole("button", { name: "文件管理", exact: true }).click();
  const nativeRoot = (await get("/v1/files?include_svg=true")).items;
  assert(!nativeRoot.some((x) => x.id === file.id));
  await page
    .getByRole("button", { name: "预览 library-note.txt", exact: true })
    .click();
  dialog = page.getByRole("dialog", {
    name: "library-note.txt",
    exact: true,
  });
  await expect(
    dialog.getByText("preserved original", { exact: true }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await page.getByRole("button", { name: "列表视图", exact: true }).click();
  await page.reload();
  await expect(browserRoot.locator(".file-items.list")).toBeVisible();
  await page.getByRole("button", { name: "卡片视图", exact: true }).click();
  record("预览真实文件并验证视图偏好在刷新后保留");
  await page.getByRole("button", { name: "深色", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "深色", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await page.screenshot({ path: resolve(evidence, "files-dark.png") });
  await page.setViewportSize({ width: 860, height: 760 });
  await page.screenshot({ path: resolve(evidence, "files-860.png") });
  assert(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
    "860px horizontal overflow",
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "浅色", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "浅色", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");

  const sourcePath = await exerciseProject(
    { page, context, origin, product, evidence, expect, browserRoot, record },
    seed,
  );
  assert.equal(errors.length, 0, "Unexpected uncaught browser errors");
  const unauthorized = await browser.newContext();
  try {
    const paths = ["/v1/app/file-projects", sourcePath];
    if (["presentation-workshop", "thought-workshop"].includes(product))
      paths.push("/v1/app/file-projects/" + seed.project.id + "/references");
    for (const path of paths) {
      const denied = await unauthorized.request.get(origin + path, {
        maxRedirects: 0,
      });
      assert(
        [401, 403].includes(denied.status()),
        "Anonymous read must be rejected, got " + denied.status(),
      );
    }
  } finally {
    await unauthorized.close();
  }
  record("未登录读取项目清单与原件均被拒绝");
  await writeFile(
    resolve(evidence, "browser.json"),
    JSON.stringify({
      application: product,
      runtime: "native Go",
      mockedRoutes: false,
      steps,
    }),
  );
} catch (error) {
  if (page)
    await page
      .screenshot({ path: resolve(evidence, "failure.png") })
      .catch(() => {});
  throw error;
} finally {
  try {
    if (context && tracing)
      await saveBrowserTrace(context, evidence, Object.values(cookies));
  } finally {
    await browser.close();
  }
}
