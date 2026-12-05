/** Real isolated gateways + browser interaction checks + per-workshop screenshots.
 * No installed application state is read. Run: node scripts/preview-workshop-logins.mjs
 */
import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import {
  mkdtemp,
  mkdir,
  writeFile,
  readFile,
  rm,
  open,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";

const workspace = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const output = resolve(workspace, ".local/login-refresh");
const require = createRequire(
  resolve(workspace, "repos/presentation-workshop/web/package.json"),
);
const { chromium } = require("@playwright/test");
const apps = [
  ["visual-workshop", "visual", "视觉创作工坊"],
  ["video-editor", "video", "视频剪辑工坊"],
  ["presentation-workshop", "presentation", "演示工坊"],
  ["thought-workshop", "thought", "思绪工坊"],
  ["galgame-workshop", "galgame", "Galgame 工坊"],
  ["audio-annotation", "annotation", "录音标注工坊"],
];
const serverCode = `
import importlib, sys, uvicorn
from pathlib import Path
module, root, port = sys.argv[1:]
root, port = Path(root), int(port)
host = importlib.import_module('fpl_' + module + '.embedded').prepare(root, port)
app = importlib.import_module('fpl_' + module + '.gateway').create_app(
    root, port=port, run_worker=False, embedded_core=host, launch_secret='isolated-preview-only')
uvicorn.run(app, host='127.0.0.1', port=port, log_level='warning')
`;
await mkdir(output, { recursive: true });
let state;
const report = [];
const browser = await chromium.launch({ channel: "chrome", headless: true });
state = await mkdtemp(join(tmpdir(), "fpl-login-preview-"));
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
try {
  for (const [index, [slug, module, title]] of apps.entries()) {
    const port = 19880 + index,
      origin = `http://127.0.0.1:${port}`;
    const log = await open(join(output, slug + ".log"), "w", 0o600);
    const child = spawn(
      resolve(workspace, "repos", slug, ".runtime/venv/bin/python"),
      ["-c", serverCode, module, join(state, slug), String(port)],
      {
        cwd: workspace,
        env: {
          ...process.env,
          PYTHONPATH: [
            resolve(workspace, "repos", slug, "python"),
            resolve(workspace, "repos/fpl-core/python"),
          ].join(":"),
        },
        stdio: ["ignore", log.fd, log.fd],
      },
    );
    let context;
    try {
      let ready = false;
      for (let attempt = 0; attempt < 150; attempt++) {
        if (child.exitCode !== null)
          throw Error(`${slug} server exited; see ${output}/${slug}.log`);
        try {
          if ((await fetch(origin + "/health")).ok) {
            ready = true;
            break;
          }
        } catch {}
        await pause(150);
      }
      assert.ok(ready, `${slug} startup timeout`);
      context = await browser.newContext({
        viewport: { width: 1440, height: 960 },
        colorScheme: "light",
      });
      const page = await context.newPage();
      const errors = [];
      page.on("pageerror", (error) => errors.push(error.message));
      await page.goto(origin + "/health");
      const login = await page.evaluate(async () =>
        (await fetch("/v1/app/login", { method: "POST" })).json(),
      );
      await page.goto(origin + login.url);
      await page.getByRole("heading", { name: title, exact: true }).waitFor();
      await page.locator(".brand img").evaluate((img) => img.decode());
      const art = page.locator(".artwork img");
      await art.evaluate((img) => img.decode());
      assert.ok(
        await art.evaluate(
          (img) => img.naturalWidth >= 1024 && img.naturalHeight >= 680,
        ),
      );
      for (const [label, width, height, scheme] of [
        ["light", 1440, 960, "light"],
        ["dark", 1440, 960, "dark"],
        ["tablet", 800, 1000, "light"],
        ["mobile", 390, 844, "light"],
      ]) {
        const captureContext = await browser.newContext({
          viewport: { width, height },
          colorScheme: scheme,
        });
        try {
          await captureContext.addCookies(await context.cookies());
          const capture = await captureContext.newPage();
          await capture.goto(origin + login.url);
          await capture
            .locator(".brand img, .artwork img")
            .evaluateAll((images) =>
              Promise.all(images.map((img) => img.decode())),
            );
          await capture.evaluate(
            () =>
              new Promise((resolve) =>
                requestAnimationFrame(() => requestAnimationFrame(resolve)),
              ),
          );
          assert.ok(
            await capture.evaluate(
              () => document.documentElement.scrollWidth <= innerWidth,
            ),
            `${slug} overflow ${label}`,
          );
          const frame = await capture.locator(".entry").boundingBox();
          assert.equal(frame.x, 0, `${slug} left edge ${label}`);
          assert.equal(frame.y, 0, `${slug} top edge ${label}`);
          assert.equal(frame.width, width, `${slug} full width ${label}`);
          assert.ok(frame.height >= height, `${slug} full height ${label}`);
          assert.equal(await capture.locator(".entry").count(), 1);
          await capture.screenshot({
            path: join(output, `${slug}-${label}.png`),
            fullPage: true,
          });
        } finally {
          await captureContext.close();
        }
      }
      await page.setViewportSize({ width: 1440, height: 960 });
      await page.getByRole("button", { name: "显示密码", exact: true }).click();
      assert.equal(
        await page.locator("#password").getAttribute("type"),
        "text",
      );
      await page.getByRole("button", { name: "隐藏密码", exact: true }).click();
      assert.equal(
        await page.locator("#password").getAttribute("type"),
        "password",
      );
      // Exercise actual failed login and its accessible error presentation.
      await page
        .getByRole("textbox", { name: "账号" })
        .fill("nonexistent-fixture");
      await page.locator("#password").fill("wrong-fixture-password");
      await page.getByRole("button", { name: "登录", exact: true }).click();
      await page.getByRole("alert").waitFor({ state: "visible" });
      assert.match(await page.getByRole("alert").innerText(), /核对账号和密码/);
      // Expired state renews without losing form input; retry opens real owner state.
      await context.clearCookies();
      await page.getByRole("button", { name: "本地进入", exact: true }).click();
      await page
        .getByText("进入链接已过期，已尝试刷新，请再试一次。", { exact: true })
        .waitFor();
      await page.getByRole("button", { name: "本地进入", exact: true }).click();
      await page.waitForURL(origin + "/core/");
      const identity = await page.evaluate(async () => {
        const response = await fetch("/v1/auth/me");
        return { status: response.status, body: await response.json() };
      });
      assert.equal(identity.status, 200);
      assert.ok(identity.body.user.is_platform_admin);
      await page.getByText("AI 能力", { exact: true }).first().waitFor();
      await page.screenshot({
        path: join(output, slug + "-entered.png"),
        fullPage: true,
      });
      assert.deepEqual(errors, []);
      report.push({
        slug,
        title,
        screenshots: ["light", "dark", "tablet", "mobile"],
        localEntry: true,
        errorAndRenewal: true,
        errors,
      });
      console.log(`${slug}: UI screenshots + real local entry passed`);
    } finally {
      await context?.close();
      if (child.exitCode === null) {
        const closed = new Promise((resolve) => child.once("exit", resolve));
        child.kill("SIGTERM");
        await Promise.race([
          closed,
          pause(15000).then(() => {
            if (child.exitCode === null) throw Error(`${slug} did not stop`);
          }),
        ]);
      }
      await log.close();
    }
  }
  // Contact sheet is rendered from the six actual desktop screenshots.
  const gallery = await browser.newPage({
    viewport: { width: 1600, height: 1930 },
    deviceScaleFactor: 1,
  });
  const cards = await Promise.all(
    apps.map(
      async ([slug, , title]) =>
        `<figure><figcaption>${title}<span>登录 / 本地进入</span></figcaption><img src="data:image/png;base64,${(await readFile(join(output, slug + "-light.png"))).toString("base64")}"></figure>`,
    ),
  );
  await gallery.setContent(
    `<html lang="zh-CN"><meta charset="utf-8"><style>*{box-sizing:border-box}body{margin:0;padding:46px;background:#e9ece5;color:#29372c;font-family:-apple-system,'PingFang SC',sans-serif}header{display:flex;align-items:end;justify-content:space-between;margin-bottom:25px}h1{font-size:28px;font-weight:600;margin:0}header span{font-size:13px;color:#6c7768}main{display:grid;grid-template-columns:1fr 1fr;gap:25px}figure{margin:0;border:1px solid #d7ded1;border-radius:13px;overflow:hidden;background:#f8faf5}figcaption{display:flex;justify-content:space-between;padding:16px 20px;font-size:15px}figcaption span{font-size:11px;color:#7a8577}img{width:100%;display:block}</style><header><h1>Future Props Lab · 工坊登录入口</h1><span>六个工坊 / 实际页面预览</span></header><main>${cards.join("")}</main></html>`,
  );
  await gallery
    .locator("img")
    .evaluateAll((images) => Promise.all(images.map((img) => img.decode())));
  await gallery.screenshot({
    path: join(output, "all-workshops.png"),
    fullPage: true,
  });
  await writeFile(
    join(output, "browser-report.json"),
    JSON.stringify(report, null, 2),
  );
} finally {
  await browser.close();
  await rm(state, { recursive: true, force: true });
}
