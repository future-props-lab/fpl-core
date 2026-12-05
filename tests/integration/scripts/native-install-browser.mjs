/** Browser actions for the real Host setup. Host never receives a browser cookie or password. */
import { readFile, mkdir, writeFile, rename, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve, join } from "node:path";
import { randomBytes } from "node:crypto";
import { redactBrowserTrace } from "./browser-trace.mjs";
const { chromium, expect } = createRequire(
  resolve("repos/presentation-workshop/web/package.json"),
)("@playwright/test");
const apps = [
  "visual-workshop",
  "video-editor",
  "presentation-workshop",
  "thought-workshop",
];
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
export async function nativeInstallBrowser({ progress, reply, output }) {
  await mkdir(output, { recursive: true });
  const browser = await chromium.launch({ headless: true, channel: "chrome" }),
    context = await browser.newContext({
      viewport: { width: 1360, height: 960 },
    }),
    page = await context.newPage();
  page.setDefaultTimeout(20000);
  const steps = [],
    errors = [],
    password = randomBytes(24).toString("base64url"),
    username = "native-managed-admin";
  let tracing = false,
    proof = "";
  page.on("pageerror", (error) => errors.push(error.message));
  async function wait(phase) {
    for (let n = 0; n < 3000; n++) {
      const state = await readFile(progress, "utf8").then(
        JSON.parse,
        () => null,
      );
      if (state?.phase === "failed") throw Error("Host setup failed");
      if (state?.phase === phase) return state;
      await delay(100);
    }
    throw Error("Host phase timed out: " + phase);
  }
  async function confirm(phase) {
    await writeFile(reply + ".tmp", JSON.stringify({ phase }), { mode: 0o600 });
    await rename(reply + ".tmp", reply);
  }
  try {
    const start = await wait("bootstrap");
    proof = new URLSearchParams(new URL(start.url).hash.slice(1)).get(
      "bootstrap_token",
    );
    await page.goto(start.url, { waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("heading", { name: "创建首个管理员", exact: true }),
    ).toBeVisible();
    expect(new URL(page.url()).hash).toBe("");
    await context.tracing.start({ screenshots: true, snapshots: true });
    tracing = true;
    await page.getByLabel("账号", { exact: true }).fill(username);
    await page.getByLabel("显示名称", { exact: true }).fill("原生载荷 Harness");
    await page.getByLabel("密码", { exact: true }).fill(password);
    await page.getByLabel("确认密码", { exact: true }).fill(password);
    const [created] = await Promise.all([
      page.waitForResponse(
        (r) =>
          new URL(r.url()).pathname === "/v1/auth/bootstrap" &&
          r.request().method() === "POST",
      ),
      page.getByRole("button", { name: "创建管理员账号", exact: true }).click(),
    ]);
    expect(created.status()).toBe(200);
    await expect(
      page.getByRole("heading", { name: "今天想从哪里开始？", exact: true }),
    ).toBeVisible();
    await expect
      .poll(() =>
        page
          .locator("img")
          .evaluateAll((images) =>
            images
              .filter((image) => image.getClientRects().length)
              .every((image) => image.complete && image.naturalWidth > 0),
          ),
      )
      .toBe(true);
    await page.screenshot({
      path: join(output, "first-admin.png"),
      fullPage: true,
    });
    steps.push("user-filled first administrator in production mode");
    await confirm("bootstrap");
    const authorization = await wait("authorization");
    await page.goto(authorization.url, { waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("heading", { name: "连接 DSH 与工坊", exact: true }),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "授权当前账号", exact: true })
      .click();
    await expect(
      page.getByRole("status").filter({ hasText: "已批准" }),
    ).toBeVisible();
    await page.screenshot({
      path: join(output, "service-approval.png"),
      fullPage: true,
    });
    await confirm("authorization");
    const current = await wait("applications");
    for (const app of apps) {
      const origin = current.origins[app];
      await page.goto(origin + "/apps/" + app, {
        waitUntil: "domcontentloaded",
      });
      await page
        .getByRole("button", { name: "使用 Core 账号登录", exact: true })
        .click();
      await expect(page).toHaveURL(origin + "/apps/" + app);
      await expect
        .poll(async () => {
          const r = await context.request.get(origin + "/v1/auth/me");
          return r.status();
        })
        .toBe(200);
      await page.goto(origin + "/core/integrations?kind=application-plugin", {
        waitUntil: "domcontentloaded",
      });
      const card = page.getByRole("region", { name: "本应用 DSH 插件连接" });
      await expect(card.getByRole("status")).toHaveText("尚未授权");
      await page.screenshot({
        path: join(output, app + "-pending.png"),
        fullPage: true,
      });
      await card
        .getByRole("button", { name: "授权插件连接", exact: true })
        .click();
      await expect(card.getByRole("status")).toHaveText("已授权 · 读写");
      await page.screenshot({
        path: join(output, app + "-approved.png"),
        fullPage: true,
      });
      steps.push(app + " separate SSO and DSH consent");
    }
    await confirm("applications");
    await wait("verified");
    const registered = async () => {
      const r = await context.request.get(
        start.origins.core + "/v1/applications",
      );
      expect(r.status()).toBe(200);
      const body = await r.json();
      return (body.items || body)
        .map((row) => row.application_id)
        .filter((id) => apps.includes(id))
        .sort();
    };
    await expect.poll(registered).toEqual([...apps].sort());
    await page.goto(start.origins.core + "/apps", {
      waitUntil: "domcontentloaded",
    });
    await page.screenshot({
      path: join(output, "four-apps-catalog.png"),
      fullPage: true,
    });
    await confirm("verified");
    await wait("detached");
    await expect.poll(registered).toEqual([]);
    await confirm("detached");
    await wait("finished");
    expect(errors).toEqual([]);
    await writeFile(
      join(output, "browser.json"),
      JSON.stringify(
        {
          passed: true,
          steps,
          errors,
          modelCalls: 0,
          privateCredentials: false,
        },
        null,
        2,
      ),
    );
  } catch (error) {
    await page
      .screenshot({
        path: join(output, "failure.png"),
        fullPage: true,
        timeout: 8000,
      })
      .catch(() => {});
    let message = String(error);
    for (const secret of [proof, password])
      if (secret) message = message.replaceAll(secret, "[redacted]");
    await writeFile(
      join(output, "browser.json"),
      JSON.stringify({ passed: false, steps, errors, error: message }, null, 2),
    );
    await confirm("failed");
    throw Error(
      "Native install browser failed; inspect sanitized browser report",
    );
  } finally {
    try {
      if (tracing) {
        await context.tracing.stop({ path: join(output, "trace.zip") });
        await redactBrowserTrace(join(output, "trace.zip"), [proof, password]);
      }
    } catch (error) {
      await rm(join(output, "trace.zip"), { force: true });
      throw error;
    } finally {
      await browser.close();
    }
  }
}
