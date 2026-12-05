import { exerciseAssistantRecords } from "./browser-scenarios/assistant-records.mjs";
import { exerciseFileImports } from "./browser-scenarios/file-imports.mjs";
import { exerciseIntegrationConfiguration } from "./browser-scenarios/integration-configuration.mjs";
import { exerciseConfigurationGuard } from "./browser-scenarios/configuration-guard.mjs";
import { exerciseSkillReads } from "./browser-scenarios/skill-reads.mjs";
import { redactBrowserTrace } from "./browser-trace.mjs";
import { exerciseAssistant } from "./browser-scenarios/assistant.mjs";
/** Real browser + native Go only. Captures failed network contracts for provider fixes. */
import { readFile, mkdir, writeFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { exercisePresentation } from "./browser-scenarios/presentation.mjs";
import { exerciseThought } from "./browser-scenarios/thought.mjs";
import { exercisePluginPairing } from "./browser-scenarios/plugin-pairing.mjs";
import { exerciseVisual } from "./browser-scenarios/visual.mjs";
import { exerciseVideo } from "./browser-scenarios/video.mjs";
import { exerciseCommonPages } from "./browser-scenarios/common-pages.mjs";
const [manifest, application, output] = process.argv.slice(2);
const { chromium, expect } = createRequire(
  resolve("repos/presentation-workshop/web/package.json"),
)("@playwright/test");
const fixture = JSON.parse(await readFile(manifest, "utf8"))[application];
if (!fixture?.origin)
  throw Error(fixture?.unavailable || "fixture unavailable");
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ headless: true, channel: "chrome" });
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
await context.tracing.start({ screenshots: true, snapshots: true });
const failures = [],
  steps = [];
const httpFailures = new Map();
const expectHTTPFailure = (response, reason) => {
  const observed = httpFailures.get(response);
  if (!observed || !reason)
    throw Error("Expected HTTP failure was not observed");
  observed.expected = reason;
};
await context.addCookies(
  Object.entries(fixture.cookies).map(([name, value]) => ({
    name,
    value,
    url: fixture.origin,
  })),
);
const page = await context.newPage();
page.on("pageerror", (e) =>
  failures.push({ kind: "script", message: e.message }),
);
page.on("response", (r) => {
  if (r.status() >= 400 && new URL(r.url()).pathname.startsWith("/v1/")) {
    const failure = {
      kind: "http",
      status: r.status(),
      method: r.request().method(),
      path: new URL(r.url()).pathname,
      query: new URL(r.url()).search,
    };
    failures.push(failure);
    httpFailures.set(r, failure);
  }
});
try {
  if (process.env.FPL_PAGE_SUITE === "common")
    await exerciseCommonPages({ page, expect, steps, output, fixture });
  else if (process.env.FPL_PAGE_SUITE === "file-imports")
    await exerciseFileImports({ page, expect, steps, output, fixture });
  else if (process.env.FPL_PAGE_SUITE === "integration-configuration")
    await exerciseIntegrationConfiguration({
      page,
      expect,
      steps,
      output,
      fixture,
    });
  else if (process.env.FPL_PAGE_SUITE === "configuration-guard")
    await exerciseConfigurationGuard({ page, expect, steps, output, fixture });
  else if (process.env.FPL_PAGE_SUITE === "skill-reads")
    await exerciseSkillReads({
      page,
      expect,
      steps,
      output,
      fixture,
      expectHTTPFailure,
    });
  else if (process.env.FPL_PAGE_SUITE === "assistant-records")
    await exerciseAssistantRecords({ page, expect, steps, output, fixture });
  else if (process.env.FPL_PAGE_SUITE === "assistant")
    await exerciseAssistant({ page, expect, steps, output, fixture });
  else {
    for (const path of ["/core/home", "/apps/" + application]) {
      await page.goto(fixture.origin + path, { waitUntil: "domcontentloaded" });
      if (path.startsWith("/core"))
        await page
          .locator(
            application === "visual-workshop"
              ? ".visual-home"
              : ".workshop-home-frame",
          )
          .waitFor({ state: "visible", timeout: 20000 });
      else
        await page
          .getByRole("button", {
            name: {
              "thought-workshop": "创建知识库",
              "presentation-workshop": "新建演示文稿",
              "video-editor": "新建剪辑",
              "visual-workshop": "新建项目",
            }[application],
            exact: true,
          })
          .first()
          .waitFor({ state: "visible", timeout: 20000 });
      await page.waitForLoadState("load");
      // A mounted React root does not prove that the public shell's styles were shipped.
      const sidebar = page.locator(".workshop-sidebar");
      if (await sidebar.count())
        await expect(sidebar).toHaveCSS("display", "flex");
      await page.waitForFunction(() =>
        Array.from(document.images).every(
          (i) => !i.getClientRects().length || i.complete,
        ),
      );
      const broken = await page
        .locator("img")
        .evaluateAll((images) =>
          images
            .filter((i) => i.getClientRects().length && i.naturalWidth === 0)
            .map((i) => i.getAttribute("src")),
        );
      if (broken.length)
        throw Error("Visible images failed: " + JSON.stringify(broken));
      await page.screenshot({
        path: resolve(
          output,
          path.startsWith("/core") ? "home.png" : "projects.png",
        ),
        fullPage: true,
      });
      steps.push({
        path,
        title: await page.title(),
        body: (await page.locator("body").innerText()).slice(0, 1200),
      });
    }
    await page
      .getByRole("button", { name: "深色", exact: true })
      .first()
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await page.screenshot({
      path: resolve(output, "dark-projects.png"),
      fullPage: true,
    });
    await page
      .getByRole("button", { name: "浅色", exact: true })
      .first()
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    const scenario = {
      page,
      expect,
      steps,
      output,
      content: process.env.FPL_PAGE_SUITE === "content",
    };
    if (application === "presentation-workshop")
      await exercisePresentation(scenario);
    if (application === "thought-workshop") await exerciseThought(scenario);
    if (application === "visual-workshop") await exerciseVisual(scenario);
    if (application === "video-editor") await exerciseVideo(scenario);
    await page.setViewportSize({ width: 1440, height: 1000 });
    await exercisePluginPairing({
      page,
      expect,
      steps,
      output,
      fixture,
      application,
    });
  }
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      {
        application,
        runtime: "native Go",
        mockedRoutes: false,
        steps,
        failures: failures.filter((failure) => !failure.expected),
        expectedFailures: failures.filter((failure) => failure.expected),
      },
      null,
      2,
    ),
  );
  const unexpected = failures.filter((failure) => !failure.expected);
  if (unexpected.length) throw Error(JSON.stringify(unexpected));
  if (
    steps.some(
      (s) =>
        s.body?.includes("页面资源加载失败") || s.body?.includes("登录已失效"),
    )
  )
    throw Error("Page did not reach authenticated content");
} catch (error) {
  await page.screenshot({
    path: resolve(output, "failure.png"),
    fullPage: true,
  });
  await writeFile(
    resolve(output, "browser.json"),
    JSON.stringify(
      {
        application,
        runtime: "native Go",
        mockedRoutes: false,
        steps,
        failures,
        error: String(error),
      },
      null,
      2,
    ),
  );
  throw error;
} finally {
  try {
    await context.tracing.stop({ path: resolve(output, "trace.zip") });
    await redactBrowserTrace(resolve(output, "trace.zip"));
  } catch (error) {
    await rm(resolve(output, "trace.zip"), { force: true });
    throw error;
  } finally {
    await browser.close();
  }
}
