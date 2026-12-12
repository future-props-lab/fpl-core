import { readFile, mkdir, writeFile } from "node:fs/promises";
import { browserTools } from "../../../scripts/browser-dependencies.mjs";
import { assertEditorFixture } from "../../../scripts/editor-fixture.mjs";
import { resolve } from "node:path";
import { createHash } from "node:crypto";
import { saveBrowserTrace } from "../../../scripts/browser-trace.mjs";
const [manifest, application, output] = process.argv.slice(2);
const { chromium, expect } = browserTools();
const f = JSON.parse(await readFile(manifest, "utf8"))[application];
if (application !== "video-editor")
  throw Error("Expected video-editor fixture");
await assertEditorFixture(manifest, application, f);
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ channel: "chrome", headless: true });
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  acceptDownloads: true,
});
await context.addCookies(
  Object.entries(f.cookies).map(([name, value]) => ({
    name,
    value,
    url: f.origin,
  })),
);
await context.tracing.start({ screenshots: true, snapshots: true });
const page = await context.newPage();
page.setDefaultTimeout(15000);
const report = { modelsCalled: 0, errors: [], requests: [], checks: [] };
const redact = (value) =>
  Object.values(f.cookies)
    .filter(Boolean)
    .reduce((v, secret) => v.replaceAll(secret, "[redacted]"), String(value));
page.on("request", (request) => {
  const path = new URL(request.url()).pathname;
  if (request.method() === "POST" && /generation|\/runs$/.test(path))
    report.modelsCalled++;
});
page.on("pageerror", (e) => report.errors.push(redact(e.message)));
page.on("response", (r) => {
  const p = new URL(r.url()).pathname;
  if (p.startsWith("/v1/"))
    report.requests.push({
      path: p,
      method: r.request().method(),
      status: r.status(),
    });
});
const op = () =>
  page.waitForResponse(
    (r) =>
      r.request().method() === "POST" &&
      new URL(r.url()).pathname.endsWith("/timeline/operations"),
  );
const sha = (b) => createHash("sha256").update(b).digest("hex");
try {
  await page.goto(f.origin + "/apps/video-editor", {
    waitUntil: "domcontentloaded",
  });
  await page
    .getByRole("button", { name: "新建剪辑", exact: true })
    .first()
    .click();
  let wait = op();
  await page.getByRole("button", { name: "纯色黑幕", exact: true }).click();
  expect((await wait).status()).toBe(200);
  await expect(page.locator("[data-clip-id]")).toHaveCount(1);
  await page.locator("[data-clip-id]").click();
  wait = op();
  await page.getByLabel("颜色", { exact: true }).fill("#123456");
  await page.getByLabel("颜色", { exact: true }).press("Tab");
  expect((await wait).status()).toBe(200);
  const duration = page.getByRole("spinbutton", { name: /片段时长/ });
  wait = op();
  await duration.fill("1");
  await duration.press("Tab");
  expect((await wait).status()).toBe(200);
  await expect(page.locator(".ve-save-state")).toContainText("已自动保存");
  const editorURL = page.url();
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.locator("[data-clip-id]").click();
  await expect(page.getByLabel("颜色", { exact: true })).toHaveValue("#123456");
  await expect(page.getByRole("spinbutton", { name: /片段时长/ })).toHaveValue(
    "1.000",
  );
  await page.screenshot({
    path: resolve(output, "saved-nonempty-timeline.png"),
    fullPage: true,
  });
  report.checks.push({
    kind: "ui-timeline-save-reload",
    color: "#123456",
    durationUs: 1000000,
    editorURL,
  });
  await page.getByRole("button", { name: "导出视频", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "导出视频", exact: true });
  await dialog
    .locator(".ve-preset-grid button")
    .filter({ hasText: "1280 × 720" })
    .filter({ hasText: "30 FPS" })
    .click();
  wait = page.waitForResponse(
    (r) =>
      r.request().method() === "POST" &&
      new URL(r.url()).pathname.endsWith("/renders/preflight"),
  );
  await dialog.getByRole("button", { name: "运行预检", exact: true }).click();
  let r = await wait;
  expect(r.status()).toBe(200);
  const preflight = await r.json();
  expect(preflight.ready).toBe(true);
  expect(preflight.frameCount).toBe(30);
  await expect(dialog).toContainText("预检通过 · 30 帧");
  await page.screenshot({
    path: resolve(output, "preflight-30frames.png"),
    fullPage: true,
  });
  wait = page.waitForResponse(
    (r) =>
      r.request().method() === "POST" &&
      new URL(r.url()).pathname.endsWith("/renders"),
  );
  await dialog
    .getByRole("button", { name: "开始确定性渲染", exact: true })
    .click();
  r = await wait;
  expect(r.status()).toBe(200);
  const task = await r.json();
  await expect(dialog).toBeHidden();
  report.checks.push({
    kind: "ui-export-preflight-submit",
    frameCount: preflight.frameCount,
    preset: "720p30",
    taskId: task.id,
  });
  await page.goto(f.origin + "/apps/video-editor", {
    waitUntil: "domcontentloaded",
  });
  await page.getByText("渲染任务", { exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "渲染任务", exact: true }),
  ).toBeVisible();
  const card = page
    .locator(".ve-task-card")
    .filter({ has: page.getByRole("link", { name: "下载视频", exact: true }) });
  await expect(card).toHaveCount(1, { timeout: 60000 });
  await expect(card).toContainText("已完成");
  const downloadLink = card.getByRole("link", {
    name: "下载视频",
    exact: true,
  });
  const href = await downloadLink.getAttribute("href");
  expect(href).toMatch(/^\/v1\/files\/[^/]+\/download$/);
  const downloadWait = page.waitForEvent("download");
  await downloadLink.click();
  const download = await downloadWait;
  expect(await download.failure()).toBeNull();
  const file = resolve(output, "page-export.mp4");
  await download.saveAs(file);
  const data = await readFile(file);
  expect(data.length).toBeGreaterThan(1000);
  const original = await context.request.get(
    f.origin + href.replace(/\/download$/, "/content"),
  );
  expect(original.status()).toBe(200);
  expect(sha(await original.body())).toBe(sha(data));
  await page.screenshot({
    path: resolve(output, "completed-download.png"),
    fullPage: true,
  });
  report.checks.push({
    kind: "ui-completed-mp4-download",
    bytes: data.length,
    sha256: sha(data),
    publicOriginalSHAEqual: true,
    suggestedFilename: download.suggestedFilename(),
  });
  // Closing Chrome alone may destroy the page before its keepalive reaches Go.
  // Await the actual editor save/retire protocol, never consent to discard.
  await page.evaluate(async () => {
    const detail = { application: "dsh-video-editor", pending: [] };
    window.dispatchEvent(new CustomEvent("fpl:close-editor-session", { detail }));
    if (!detail.pending.length) throw Error("Missing native editor lease");
    await Promise.all(detail.pending);
  });
  report.editorClosed = true;
  expect(report.modelsCalled).toBe(0);
  expect(report.errors).toEqual([]);
  expect(
    report.requests.filter(
      (r) => r.method === "POST" && /generation|\/runs$/.test(r.path),
    ),
  ).toEqual([]);
} catch (e) {
  report.failure = redact(e).slice(0, 1800);
  process.exitCode = 1;
  await page.screenshot({
    path: resolve(output, "failure.png"),
    fullPage: true,
  });
} finally {
  try {
    await writeFile(
      resolve(output, "browser.json"),
      JSON.stringify(report, null, 2),
    );
    await saveBrowserTrace(context, output, Object.values(f.cookies));
  } finally {
    await browser.close();
  }
}
