/** Actual native stop + browser flush. Only generated fixture binaries/data are accepted. */
import { readFile, mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve, dirname } from "node:path";
import { execFile, spawn } from "node:child_process";
import { promisify } from "node:util";
import { exercisePresentation } from "./browser-scenarios/presentation.mjs";
import { exerciseThought } from "./browser-scenarios/thought.mjs";
import { exerciseVisual } from "./browser-scenarios/visual.mjs";
import { exerciseVideo } from "./browser-scenarios/video.mjs";
const [manifest, application, output] = process.argv.slice(2);
const fixture = JSON.parse(await readFile(manifest, "utf8"))[application],
  control = fixture.control;
if (
  !control?.dataRoot.startsWith(dirname(manifest) + "/") ||
  !control.binary.startsWith(dirname(manifest) + "/")
)
  throw Error("Requires owned synthetic fixture");
const { chromium, expect } = createRequire(
  resolve("repos/presentation-workshop/web/package.json"),
)("@playwright/test");
const cli = async (action) => {
  const { stdout } = await promisify(execFile)(
    control.binary,
    [action, "--data-root", control.dataRoot],
    { timeout: 45000, maxBuffer: 1024 * 1024 },
  );
  const state = JSON.parse(stdout);
  expect(state.schema_version).toBe(1);
  expect(state.runtime).toBe("go");
  expect(state.service).toBe("dsh-" + application);
  return state;
};
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ headless: true, channel: "chrome" }),
  context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
await context.tracing.start({ screenshots: true, snapshots: true });
await context.addCookies(
  Object.entries(fixture.cookies).map(([name, value]) => ({
    name,
    value,
    url: fixture.origin,
  })),
);
const page = await context.newPage(),
  steps = [],
  sessions = [],
  writes = [],
  pending = [],
  errors = [];
let restarted;
page.on("pageerror", (e) => errors.push(e.message));
page.on("response", (r) => {
  const path = new URL(r.url()).pathname,
    request = r.request();
  if (path === "/v1/app/editor-session")
    pending.push(
      r
        .json()
        .then((state) =>
          sessions.push({
            input: request.postDataJSON(),
            status: r.status(),
            phase: state.phase,
          }),
        )
        .catch(() => {}),
    );
  else if (
    request.method() !== "GET" &&
    request.method() !== "HEAD" &&
    path.startsWith("/v1/")
  )
    writes.push({
      path,
      status: r.status(),
      editorHeader: Boolean(request.headers()["x-fpl-editor-session"]),
    });
});
try {
  await page.goto(fixture.origin + "/apps/" + application, {
    waitUntil: "domcontentloaded",
  });
  await {
    "presentation-workshop": exercisePresentation,
    "thought-workshop": exerciseThought,
    "visual-workshop": exerciseVisual,
    "video-editor": exerciseVideo,
  }[application]({ page, expect, steps, output, content: true });
  const target = steps.find((step) => step.editorURL || step.projectURL);
  if (application !== "thought-workshop")
    await page.goto(target.editorURL || target.projectURL, {
      waitUntil: "domcontentloaded",
    });
  await page.setViewportSize({ width: 1440, height: 1000 });
  const field =
    application === "presentation-workshop"
      ? page.getByRole("textbox", { name: "文稿名称", exact: true })
      : application === "visual-workshop"
        ? page.locator(".canvas-node.text textarea")
        : application === "video-editor"
          ? page.getByRole("textbox", { name: "项目名称", exact: true })
          : page.getByRole("textbox", { name: "笔记正文", exact: true });
  await expect(field).toBeVisible();
  await expect
    .poll(
      () =>
        sessions.filter((s) => s.status === 200 && s.phase === "idle").length,
    )
    .toBeGreaterThan(0);
  // Real browser DOM events exercise the IME guard, without a paid/native input-method dependency.
  await page.evaluate(() =>
    document.dispatchEvent(
      new CompositionEvent("compositionstart", {
        bubbles: true,
        data: "组合文字",
      }),
    ),
  );
  let rejected = false;
  try {
    await cli("stop");
  } catch (error) {
    rejected = true;
    expect(error.stderr).toMatch(/editor|保存|停止/i);
  }
  expect(rejected).toBe(true);
  expect((await cli("status")).running).toBe(true);
  await page.screenshot({
    path: resolve(output, "blocked.png"),
    fullPage: true,
  });
  await page.evaluate(() =>
    document.dispatchEvent(
      new CompositionEvent("compositionend", {
        bubbles: true,
        data: "组合文字",
      }),
    ),
  );
  expect((await cli("resume")).running).toBe(true);
  await expect
    .poll(() => page.locator("#root").evaluate((root) => root.inert))
    .toBe(false);
  await expect.poll(() => sessions.at(-1)?.phase).toBe("idle");
  steps.push({
    action: "composition-refuses-stop-explicit-resume",
    realBrowserEvents: true,
    runningAfterRefusal: true,
  });
  if (application === "presentation-workshop")
    await page
      .getByRole("button", { name: "演示者备注", exact: false })
      .click();
  if (application === "video-editor")
    await page.locator("[data-clip-id]").click();
  const value =
    application === "video-editor" ? "#654321" : "停服屏障内保存的正文";
  const dirty =
    application === "presentation-workshop"
      ? page.getByRole("textbox", { name: "演示者备注", exact: true })
      : application === "video-editor"
        ? page.getByLabel("颜色", { exact: true })
        : field;
  const before = sessions.length;
  await dirty.fill(value);
  // No Save/Tab action: the common controller blurs and drains the app-owned queue.
  await page.screenshot({
    path: resolve(output, "dirty-editor.png"),
    fullPage: true,
  });
  const stopped = await cli("stop");
  expect(stopped.running).toBe(false);
  await Promise.all(pending);
  expect(
    sessions
      .slice(before)
      .some((s) => s.input.saved === true && s.status === 200),
  ).toBe(true);
  steps.push({
    action: "dirty-editor-native-stop",
    stopped,
    acknowledged: true,
  });
  restarted = spawn(
    control.binary,
    [
      "serve",
      "--data-root",
      control.dataRoot,
      "--port",
      new URL(fixture.origin).port,
      "--web-root",
      control.webRoot,
    ],
    {
      stdio: ["ignore", "pipe", "pipe"],
      env: { ...process.env, ...control.environment },
    },
  );
  let stderr = "";
  restarted.stderr.on("data", (chunk) => {
    stderr += chunk;
  });
  await new Promise((resolve, reject) => {
    const timer = setTimeout(
      () => reject(Error("Restart timeout " + stderr)),
      20000,
    );
    restarted.once("error", reject);
    restarted.once("exit", (code) =>
      reject(Error("Restart exited " + code + " " + stderr)),
    );
    restarted.stdout.on("data", (data) => {
      if (String(data).includes(fixture.origin)) {
        clearTimeout(timer);
        resolve();
      }
    });
  });
  await page.reload({ waitUntil: "domcontentloaded" });
  if (application === "presentation-workshop")
    await page
      .getByRole("button", { name: "演示者备注", exact: false })
      .click();
  if (application === "video-editor")
    await page.locator("[data-clip-id]").click();
  if (application === "thought-workshop")
    await expect(dirty).toContainText(value);
  else await expect(dirty).toHaveValue(value);
  await page.screenshot({
    path: resolve(output, "restarted-editor.png"),
    fullPage: true,
  });
  steps.push({
    action: "restart-same-data-root-retains-editor-content",
    value,
  });
  expect(errors).toEqual([]);
  expect(writes.filter((w) => w.status >= 400)).toEqual([]);
  expect(writes.some((w) => w.editorHeader)).toBe(true);
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      {
        application,
        runtime: "native Go",
        mockedRoutes: false,
        steps,
        sessions,
        writes,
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
      { application, steps, sessions, writes, errors, error: String(error) },
      null,
      2,
    ),
  );
  throw error;
} finally {
  await context.tracing.stop({ path: resolve(output, "trace.zip") });
  await browser.close();
  // This is the exact child handle created above, not a PID discovered from a runtime file.
  if (restarted && restarted.exitCode === null) {
    restarted.kill("SIGTERM");
    await new Promise((resolve) => {
      const timer = setTimeout(() => {
        restarted.kill("SIGKILL");
        resolve();
      }, 5000);
      restarted.once("exit", () => {
        clearTimeout(timer);
        resolve();
      });
    });
  }
}
