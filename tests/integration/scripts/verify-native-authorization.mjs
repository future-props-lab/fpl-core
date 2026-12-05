import { redactBrowserTrace } from "./browser-trace.mjs";
/** Existing-account branch: real browser sign-in/approval, provider-owned connect, separate DSH consent. */
import { readFile, writeFile, mkdir, stat, rm } from "node:fs/promises";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { createRequire } from "node:module";
import { resolve } from "node:path";
const [manifest, output] = process.argv.slice(2),
  fixtures = JSON.parse(await readFile(manifest, "utf8"));
const core = fixtures._core,
  authorization = core.authorization,
  application = authorization.application,
  app = fixtures[application];
const { chromium, expect } = createRequire(
  resolve("repos/presentation-workshop/web/package.json"),
)("@playwright/test");
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ headless: true, channel: "chrome" }),
  context = await browser.newContext({
    viewport: { width: 1360, height: 960 },
  }),
  page = await context.newPage();
await context.tracing.start({ screenshots: true, snapshots: true });
page.setDefaultTimeout(15000);
const steps = [],
  paths = [],
  errors = [];
page.on("request", (request) => paths.push(new URL(request.url()).pathname));
page.on("pageerror", (error) => errors.push(error.message));
const root = authorization.dataRoot,
  grantFile = resolve(output, "private-grant.json");
const control = async (action, ...extra) =>
  JSON.parse(
    (
      await promisify(execFile)(
        app.control.binary,
        [action, "--data-root", root, ...extra],
        { env: { ...process.env, ...app.control.environment }, timeout: 45000 },
      )
    ).stdout,
  );
let started = false;
try {
  await page.goto(authorization.url, { waitUntil: "domcontentloaded" });
  await expect(
    page.getByRole("button", { name: "登录 Core", exact: true }),
  ).toBeVisible();
  expect(paths).not.toContain("/v1/session/local");
  await page.getByLabel("账号", { exact: true }).fill(authorization.username);
  await page.getByLabel("密码", { exact: true }).fill(authorization.password);
  await page.getByRole("button", { name: "登录 Core", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "连接应用与工坊", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".studio-page strong")).toHaveText(
    authorization.username,
  );
  const identity = await context.request.get(core.origin + "/v1/identity/me");
  expect(identity.status()).toBe(200);
  expect((await identity.json()).account.id).toBe(authorization.accountId);
  await expect(
    page.getByText("Native browser authorization acceptance", { exact: false }),
  ).toBeVisible();
  await page.screenshot({
    path: resolve(output, "approval.png"),
    fullPage: true,
  });
  const [approved] = await Promise.all([
    page.waitForResponse((response) =>
      new URL(response.url()).pathname.endsWith("/approve"),
    ),
    page.getByRole("button", { name: "授权当前账号", exact: true }).click(),
  ]);
  expect(approved.status()).toBe(200);
  await expect(
    page.getByRole("status").filter({ hasText: "已批准" }),
  ).toBeVisible();
  const response = await fetch(
    core.origin + "/v1/setup/authorizations/" + authorization.id + "/exchange",
    {
      method: "POST",
      headers: { Origin: core.origin, "Content-Type": "application/json" },
      body: JSON.stringify({ verifier: authorization.verifier }),
      redirect: "error",
    },
  );
  expect(response.status).toBe(200);
  const result = await response.json();
  expect(result.account_id).toBe(authorization.accountId);
  const grant = result.applications["dsh-" + application];
  expect(grant.account_id).toBe(authorization.accountId);
  await writeFile(grantFile, JSON.stringify(grant), {
    mode: 0o600,
    flag: "wx",
  });
  const connected = await control(
    "connect-core",
    "--authorization-file",
    grantFile,
  );
  expect(connected.account_id).toBe(authorization.accountId);
  expect(connected.status).toBe("ready");
  expect(
    await stat(root + "/plugin.json").then(
      () => true,
      () => false,
    ),
  ).toBe(false);
  steps.push({
    action: "explicit-core-login-browser-approve-host-proof-provider-connect",
    serviceConnected: true,
    dshConsentStillRequired: true,
    automaticLocalSession: false,
  });
  await control(
    "start",
    "--port",
    new URL(app.origin).port,
    "--web-root",
    app.control.webRoot,
  );
  started = true;
  const coreCsrf = (await context.cookies()).find(
    (cookie) => cookie.name === "core_csrf",
  )?.value;
  expect(
    (
      await context.request.post(core.origin + "/v1/identity/logout", {
        headers: { Origin: core.origin, "X-Core-CSRF": coreCsrf },
      })
    ).status(),
  ).toBe(200);
  await page.goto(app.origin + "/apps/" + application, {
    waitUntil: "domcontentloaded",
  });
  await expect(
    page.getByRole("button", { name: "使用 Core 账号登录", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "使用 Core 账号登录", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "登录 Core", exact: true }),
  ).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/auth/login");
  await page.getByLabel("账号", { exact: true }).fill(authorization.username);
  await page.getByLabel("密码", { exact: true }).fill(authorization.password);
  await page.getByRole("button", { name: "登录 Core", exact: true }).click();
  await expect(page).toHaveURL(app.origin + "/apps/" + application);
  await expect
    .poll(async () => {
      const r = await context.request.get(app.origin + "/v1/auth/me");
      return r.status() === 200 ? (await r.json()).user.id : null;
    })
    .toBe(authorization.accountId);
  await page.goto(app.origin + "/core/integrations?kind=application-plugin", {
    waitUntil: "domcontentloaded",
  });
  const card = page.getByRole("region", { name: "本应用 DSH 插件连接" });
  await expect(card.getByRole("status")).toHaveText("尚未授权");
  await page.screenshot({
    path: resolve(output, "dsh-pending.png"),
    fullPage: true,
  });
  await card.getByRole("button", { name: "授权插件连接", exact: true }).click();
  await expect(card.getByRole("status")).toHaveText("已授权 · 读写");
  const credential = JSON.parse(await readFile(root + "/plugin.json", "utf8"));
  expect(
    (
      await fetch(
        app.origin +
          "/v1/" +
          application +
          (application === "thought-workshop"
            ? "/knowledge-bases"
            : "/projects"),
        {
          headers: { Authorization: "Bearer " + credential.token },
        },
      )
    ).status,
  ).toBe(200);
  await page.screenshot({
    path: resolve(output, "dsh-approved.png"),
    fullPage: true,
  });
  steps.push({
    action: "application-sso-then-separate-browser-dsh-consent",
    nativeBearerRead: 200,
    credentialsInReport: false,
  });
  expect(errors).toEqual([]);
  expect(paths).not.toContain("/v1/session/local");
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      {
        passed: true,
        modelCalls: 0,
        mockedRoutes: false,
        branch: "existing-account",
        steps,
        errors,
      },
      null,
      2,
    ),
  );
} catch (error) {
  await page
    .screenshot({ path: resolve(output, "failure.png"), fullPage: true })
    .catch(() => {});
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      { passed: false, steps, errors, error: String(error) },
      null,
      2,
    ),
  );
  throw error;
} finally {
  await rm(grantFile, { force: true });
  await page.goto("about:blank").catch(() => {});
  await new Promise((resolve) => setTimeout(resolve, 100));
  try {
    await context.tracing.stop({ path: resolve(output, "trace.zip") });
    await redactBrowserTrace(resolve(output, "trace.zip"), [
      authorization.password,
    ]);
  } catch (error) {
    await rm(resolve(output, "trace.zip"), { force: true });
    throw error;
  } finally {
    await browser.close();
  }
  if (started) {
    await new Promise((resolve) => setTimeout(resolve, 100));
    await control("stop");
  }
}
