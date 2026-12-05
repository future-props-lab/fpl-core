import { redactBrowserTrace } from "./browser-trace.mjs";
/** Production mode: provider proof -> actual user form -> durable password account; no virtual login. */
import { readFile, mkdir, writeFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { resolve } from "node:path";
const [manifest, output] = process.argv.slice(2),
  fixture = JSON.parse(await readFile(manifest, "utf8"));
const { chromium, expect } = createRequire(
  resolve("repos/presentation-workshop/web/package.json"),
)("@playwright/test");
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ headless: true, channel: "chrome" }),
  context = await browser.newContext({
    viewport: { width: 1320, height: 960 },
  }),
  page = await context.newPage();
const paths = [],
  errors = [],
  httpFailures = [],
  steps = [];
let tracing = false;
page.setDefaultTimeout(15000);
page.on("request", (request) => paths.push(new URL(request.url()).pathname));
page.on("pageerror", (error) => errors.push(error.message));
page.on("response", (response) => {
  const path = new URL(response.url()).pathname;
  if (
    response.status() >= 400 &&
    path.startsWith("/v1/") &&
    !(path === "/v1/identity/me" && response.status() === 401)
  )
    httpFailures.push({ path, status: response.status() });
});
const cli = async (action, ...args) =>
  JSON.parse(
    (
      await promisify(execFile)(
        fixture.binary,
        [action, "--data-root", fixture.dataRoot, ...args],
        { timeout: 45000 },
      )
    ).stdout,
  );
try {
  const local = await context.request.post(
    fixture.origin + "/v1/session/local",
    { headers: { Origin: fixture.origin } },
  );
  expect(local.status()).toBe(403);
  await page.goto(fixture.link.url, { waitUntil: "domcontentloaded" });
  await expect(
    page.getByRole("heading", { name: "创建首个管理员", exact: true }),
  ).toBeVisible();
  expect(Boolean(new URL(page.url()).hash)).toBe(false);
  // The private URL must never be captured in the trace; start only after fragment removal.
  await context.tracing.start({ screenshots: true, snapshots: true });
  tracing = true;
  await page.getByLabel("账号", { exact: true }).fill(fixture.username);
  await page.getByLabel("显示名称", { exact: true }).fill("原生首管理员验收");
  await page.getByLabel("密码", { exact: true }).fill(fixture.password);
  await page.getByLabel("确认密码", { exact: true }).fill(fixture.password);
  await page.screenshot({
    path: resolve(output, "first-admin-form.png"),
    fullPage: true,
  });
  const invalid = await page.locator("form").evaluate((form) =>
    Array.from(form.elements)
      .filter((field) => field.validity && !field.validity.valid)
      .map((field) => ({
        field: field.closest("label")?.firstChild?.textContent?.trim(),
        patternMismatch: field.validity.patternMismatch,
        valueMissing: field.validity.valueMissing,
        tooShort: field.validity.tooShort,
      })),
  );
  expect(invalid).toEqual([]);
  steps.push({ action: "first-admin-form-ready", valid: true });
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify({ stage: "before-create", steps }, null, 2),
  );
  const [created] = await Promise.all([
    page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/v1/auth/bootstrap" &&
        response.request().method() === "POST",
      { timeout: 20000 },
    ),
    page.getByRole("button", { name: "创建管理员账号", exact: true }).click(),
  ]);
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify({
      stage: "create-response",
      status: created.status(),
      steps,
    }),
  );
  expect(created.status()).toBe(200);
  const first = await Promise.race([
    created.json(),
    new Promise((_, reject) =>
      setTimeout(
        () => reject(new Error("bootstrap response body timed out")),
        8000,
      ),
    ),
  ]);
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify({ stage: "create-body", steps }),
  );
  expect(first.owner.username).toBe(fixture.username);
  expect(first.owner.role).toBe("admin");
  const identity = await context.request.get(
    fixture.origin + "/v1/identity/me",
    { timeout: 10000 },
  );
  expect(identity.status()).toBe(200);
  expect((await identity.json()).account.id).toBe(first.owner.id);
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify({ stage: "before-bootstrap-link", steps }),
  );
  expect((await cli("bootstrap-link")).needs_setup).toBe(false);
  expect(paths).not.toContain("/v1/session/local");
  await page.screenshot({
    path: resolve(output, "first-admin-created.png"),
    fullPage: true,
  });
  steps.push({
    action: "production-mode-browser-creates-real-admin",
    virtualSessionDenied: true,
    privateFragmentRemoved: true,
    oneTimeProofConsumed: true,
  });
  const csrf = (await context.cookies()).find(
    (cookie) => cookie.name === "core_csrf",
  )?.value;
  expect(
    (
      await context.request.post(fixture.origin + "/v1/identity/logout", {
        headers: { Origin: fixture.origin, "X-Core-CSRF": csrf },
      })
    ).status(),
  ).toBe(200);
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(
    page.getByRole("button", { name: "登录 Core", exact: true }),
  ).toBeVisible();
  await page.getByLabel("账号", { exact: true }).fill(fixture.username);
  await page.getByLabel("密码", { exact: true }).fill(fixture.password);
  await page.getByRole("button", { name: "登录 Core", exact: true }).click();
  await expect
    .poll(async () => {
      const result = await context.request.get(
        fixture.origin + "/v1/identity/me",
      );
      return result.status() === 200 ? (await result.json()).account.id : null;
    })
    .toBe(first.owner.id);
  expect((await cli("stop")).running).toBe(false);
  expect(
    (
      await cli(
        "start",
        "--port",
        new URL(fixture.origin).port,
        "--web-root",
        fixture.webRoot,
      )
    ).running,
  ).toBe(true);
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect
    .poll(async () => {
      const result = await context.request.get(
        fixture.origin + "/v1/identity/me",
      );
      return result.status() === 200 ? (await result.json()).account.id : null;
    })
    .toBe(first.owner.id);
  expect((await cli("bootstrap-link")).needs_setup).toBe(false);
  expect(paths).not.toContain("/v1/session/local");
  await page.screenshot({
    path: resolve(output, "first-admin-restarted.png"),
    fullPage: true,
  });
  steps.push({
    action: "password-sign-in-and-same-root-restart",
    sameAccountRetained: true,
    bootstrapStillConsumed: true,
  });
  expect(errors).toEqual([]);
  expect(httpFailures).toEqual([]);
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      {
        passed: true,
        modelCalls: 0,
        developmentLocalSession: false,
        steps,
        errors,
        httpFailures,
      },
      null,
      2,
    ),
  );
} catch (error) {
  await page
    .screenshot({
      path: resolve(output, "failure.png"),
      fullPage: true,
      timeout: 8000,
    })
    .catch(() => {});
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      { passed: false, steps, errors, httpFailures, error: String(error) },
      null,
      2,
    ),
  );
  throw error;
} finally {
  try {
    if (tracing) {
      await Promise.race([
        context.tracing.stop({ path: resolve(output, "trace.zip") }),
        new Promise((_, reject) =>
          setTimeout(() => reject(new Error("trace close timed out")), 8000),
        ),
      ]);
      await redactBrowserTrace(resolve(output, "trace.zip"), [
        fixture.password,
        new URLSearchParams(new URL(fixture.link.url).hash.slice(1)).get(
          "bootstrap_token",
        ),
      ]);
    }
  } catch (error) {
    await rm(resolve(output, "trace.zip"), { force: true });
    throw error;
  } finally {
    await Promise.race([
      browser.close(),
      new Promise((resolve) => setTimeout(resolve, 8000)),
    ]);
    await cli("stop");
  }
}
