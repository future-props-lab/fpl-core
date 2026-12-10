import { test, expect, type Page } from "@playwright/test";
import { build } from "esbuild";
import { readFile, mkdir } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
let script: string;
const longProject = "先别急着当主角｜U17复核完整版｜一个足够长的测试项目名称";
test.beforeAll(async () => {
  const result = await build({
    entryPoints: [resolve(root, "web/e2e/fixtures/file-browser-selectors.tsx")],
    bundle: true,
    write: false,
    format: "iife",
    jsx: "automatic",
    define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
    alias: Object.fromEntries(
      ["app", "features", "shared", "platform", "generated"].map((key) => [
        "@" + key,
        resolve(root, "web/src", key),
      ]),
    ),
    loader: { ".css": "empty" },
    plugins: [
      {
        name: "inline-css",
        setup(build) {
          build.onResolve({ filter: /\.css\?inline$/ }, (args) => ({
            path: args.path.startsWith("@shared/")
              ? resolve(root, "web/src/shared", args.path.slice(8, -7))
              : resolve(args.resolveDir, args.path.slice(0, -7)),
            namespace: "inline-css",
          }));
          build.onLoad(
            { filter: /.*/, namespace: "inline-css" },
            async (args) => ({
              contents: await readFile(args.path, "utf8"),
              loader: "text",
            }),
          );
        },
      },
    ],
  });
  script = result.outputFiles[0].text;
  await mkdir(resolve(root, ".local/file-browser-selectors"), {
    recursive: true,
  });
});
async function mount(page: Page, mode = "manager") {
  await page.route('http://127.0.0.1:19885/**', route => route.fulfill({contentType:'text/html',body:'<html lang="zh-CN"><head><meta name="viewport" content="width=device-width,initial-scale=1"></head><body></body></html>'}));
  await page.goto('http://127.0.0.1:19885/');
  await page.addScriptTag({ content: script });
  await page.evaluate((mode) => (window as any).mountFileBrowser(mode), mode);
  await expect(page.locator(".browser-skeletons")).toHaveCount(0);
  await expect(page.locator("select")).toHaveCount(0);
}
const state = (page: Page) =>
  page.evaluate(() => (window as any).fixtureState());

test("项目弹窗支持搜索、明确确认、取消、返回文件库及长名称窄屏", async ({
  page,
}) => {
  await mount(page);
  const trigger = page.getByRole("button", { name: "项目范围", exact: true });
  await trigger.click();
  let dialog = page.getByRole("dialog", { name: "选择项目", exact: true });
  await expect(dialog.getByRole("searchbox")).toBeFocused();
  await dialog.getByRole("searchbox").fill("U17");
  await expect(dialog.getByRole("radio")).toHaveCount(1);
  await dialog.getByRole("radio", { name: longProject, exact: true }).check();
  expect((await state(page)).changes).toEqual([]);
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await expect(trigger).toBeFocused();
  expect((await state(page)).changes).toEqual([]);
  for (const width of [1280, 375])
    for (const theme of ["light", "dark"]) {
      await page.setViewportSize({ width, height: 800 });
      await page.evaluate((theme) => {
        document.documentElement.dataset.theme = theme;
      }, theme);
      await trigger.click();
      dialog = page.getByRole("dialog", { name: "选择项目", exact: true });
      await dialog.getByRole("searchbox").fill("U17");
      await dialog
        .getByRole("radio", { name: longProject, exact: true })
        .check();
      expect(
        await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth),
      ).toBe(true);
      const rect = (await dialog.boundingBox())!;
      expect(rect.x).toBeGreaterThanOrEqual(0);
      expect(rect.x + rect.width).toBeLessThanOrEqual(width);
      expect(rect.height).toBeLessThanOrEqual(800 - 32);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      await dialog.screenshot({
        path: resolve(
          root,
          `.local/file-browser-selectors/${theme}-${width}.png`,
        ),
      });
      await page.keyboard.press("Escape");
      await expect(trigger).toBeFocused();
    }
  await trigger.click();
  dialog = page.getByRole("dialog", { name: "选择项目", exact: true });
  await dialog.getByRole("searchbox").fill("U17");
  await dialog.getByRole("radio", { name: longProject, exact: true }).check();
  await dialog.getByRole("button", { name: "确认选择", exact: true }).click();
  expect((await state(page)).changes).toEqual(["project-73"]);
  await expect(trigger).toHaveText(longProject);
  await trigger.click();
  dialog = page.getByRole("dialog", { name: "选择项目", exact: true });
  await dialog.getByRole("searchbox").fill("没有这个项目");
  await expect(dialog.getByRole("status")).toContainText("没有匹配的结果");
  await dialog.getByRole("searchbox").fill("文件库");
  await dialog.getByRole("radio", { name: "文件库", exact: true }).check();
  await dialog.getByRole("button", { name: "确认选择", exact: true }).click();
  expect((await state(page)).changes).toEqual(["project-73", ""]);
  await expect(trigger).toHaveText("文件库");
});

test("文件类型和排序使用自定义选项，支持键盘操作", async ({ page }) => {
  await mount(page);
  await expect(page.locator(".file-asset-item")).toHaveCount(2);
  const kind = page.getByRole("combobox", { name: "文件类型", exact: true });
  await kind.click();
  await page.getByRole("option", { name: "文本", exact: true }).click();
  await expect(page.locator(".file-asset-item")).toHaveCount(1);
  await kind.focus();
  await page.keyboard.press("Home");
  await page.keyboard.press("Enter");
  await expect(page.locator(".file-asset-item")).toHaveCount(2);
  await page.getByRole("combobox", { name: "文件排序", exact: true }).click();
  await page.getByRole("option", { name: "按名称", exact: true }).click();
  await expect(page.locator(".file-item-main").first()).toHaveAttribute(
    "aria-label",
    "预览 A说明.txt",
  );
});

test("跨项目选用弹窗取消不改变来源，Escape 只关闭最上层", async ({ page }) => {
  await mount(page, "picker");
  await page.getByRole("tab", { name: "其他项目", exact: true }).click();
  const trigger = page.getByRole("button", { name: "来源项目", exact: true });
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: "选择项目", exact: true });
  await expect(
    dialog.getByRole("radio", { name: "测试项目 0", exact: true }),
  ).toHaveCount(0);
  await dialog.getByRole("searchbox").fill("U17");
  await dialog.getByRole("radio", { name: longProject, exact: true }).check();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  expect((await state(page)).closed).toBe(0);
  await expect(trigger).toBeFocused();
  await expect(trigger).not.toHaveText(longProject);
  await trigger.click();
  await dialog.getByRole("searchbox").fill("U17");
  await dialog.getByRole("radio", { name: longProject, exact: true }).check();
  await dialog.getByRole("button", { name: "确认选择", exact: true }).click();
  await expect(trigger).toHaveText(longProject);
  expect((await state(page)).requests.at(-1).projectId).toBe("project-73");
  await page.getByRole("combobox", { name: "文件类型", exact: true }).click();
  await page.keyboard.press("Escape");
  expect((await state(page)).closed).toBe(0);
});

test("移动目录通过搜索弹窗选择，确认目的地后才提交移动", async ({ page }) => {
  await mount(page);
  await page.locator('summary[aria-label="A说明.txt 的更多操作"]').click();
  await page.getByRole("menuitem", { name: "移动到…", exact: true }).click();
  const editor = page.getByRole("dialog").filter({
    has: page.getByRole("button", { name: "目标文件夹", exact: true }),
  });
  await editor.getByRole("button", { name: "目标文件夹", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "选择目标文件夹",
    exact: true,
  });
  await dialog.getByRole("searchbox").fill("目标素材");
  await dialog
    .getByRole("radio", { name: "目标素材目录", exact: true })
    .check();
  expect((await state(page)).moves).toEqual([]);
  await dialog.getByRole("button", { name: "确认选择", exact: true }).click();
  await expect(editor).toBeVisible();
  expect((await state(page)).moves).toEqual([]);
  await editor.getByRole("button", { name: "确认", exact: true }).click();
  expect((await state(page)).moves).toEqual([
    { item: "text", folder: "target" },
  ]);
});

test("项目列表失败后可在弹窗中重试", async ({ page }) => {
  await mount(page, "error");
  await page.getByRole("button", { name: "项目范围", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "选择项目", exact: true });
  await expect(dialog.getByRole("alert")).toContainText("模拟项目列表读取失败");
  await page.evaluate(() => (window as any).recoverProjects());
  await dialog.getByRole("button", { name: "重试", exact: true }).click();
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  await dialog.getByRole("searchbox").fill("U17");
  await expect(dialog.getByRole("radio")).toHaveCount(1);
});
