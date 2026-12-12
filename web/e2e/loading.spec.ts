import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "loading",
    `
 import React from "react";
 import {createRoot} from "react-dom/client";
 import {createLoadingScene,createLoadingState,ProgressBar} from "@fpl/loading";
 import {startBootLoading, startWorkshop} from "@fpl/loading/boot";
 import "@fpl/loading/styles.css";
 import {LoadingScene as CoreScene} from "@shared/ui/LoadingScene";
 import {configureCorePlatform} from "@platform/embedded";

 const mode=location.search.slice(1);
 const host=document.getElementById("root");
 if (mode.startsWith("entry-")) {
   const icon = document.createElement("link");
   icon.rel = "icon";
   icon.href = "/app-icon.svg";
   document.head.append(icon);
   history.replaceState(null, "", mode === "entry-core" ? "/core/home" : "/?tab=recent#open");
   window.entries = [];
   const load = async entry => {
     window.entries.push(entry);
     if (mode === "entry-fail") throw Error("private load failure");
     host.textContent = entry;
   };
   void startWorkshop({
     icon: mode === "entry-core" ? "/art/local.svg" : undefined,
     rootPath: mode === "entry-default" ? undefined : "/apps/fixture",
     loadCore: () => load("core"),
     loadWorkshop: () => load("workshop"),
   });
 } else if (mode==="core"){
   const root=createRoot(host);
   window.selectBrand = enabled => {
     configureCorePlatform({localBrand:enabled,assetPrefix:"/fixture",apiPrefix:"/v1/core",routePrefix:"/core",csrfCookie:"fixture"});
     root.render(<CoreScene />);
   };
   window.selectBrand(false);
 } else if (mode==="boot"){
   host.innerHTML='<div class="fpl-boot-loading"><span class="fpl-loading-scene"><img data-src="/art/poster.svg" alt="" /><span><video data-poster="/art/poster.svg" data-src="/art/clip.webm"></video></span></span></div>';
   window.dispose=startBootLoading();
 }else{
   const LoadingScene=createLoadingScene({
    fallback:mode==="double"?"double":"ring",
    getArtwork:()=>mode==="brand"?{
     dial:"/art/dial.svg",poster:"/art/poster.svg",webpPoster:"/art/not-found.webp",animation:"/art/clip.webm"
    }:undefined,
   });
   const LoadingState=createLoadingState({LoadingScene,formatFileSize:n=>n+" B"});
   const root=createRoot(host);
   const transfer={direction:"upload",phase:"transferring",loaded:5,total:20,bytesPerSecond:2};
   root.render(
    mode==="transfer" ? <>
     <LoadingState progress={transfer} label="传输" delay={0}/>
     <LoadingState progress={{...transfer,phase:"processing"}} variant="inline" delay={0}/>
     <ProgressBar label="超出" value={400}/>
    </> : <LoadingState label="读取中" variant="page" delay={mode==="delay"?150:0}/>
   );
 }
 `,
  );
});
test.afterAll(async () => fixture?.close());

test("workshop boot picks one entry, preserving native callback and icon policy", async ({page}) => {
  for (const [mode, path, entry, icon] of [
    ["core", "/core/home", "core", "/art/local.svg"],
    ["root", "/apps/fixture?tab=recent#open", "workshop", "/app-icon.svg"],
    ["default", "/?tab=recent#open", "workshop", "/app-icon.svg"],
  ]) {
    await page.goto(fixture.url + "?entry-" + mode);
    await expect(page.locator("#root")).toHaveText(entry);
    expect(page.url()).toBe(new URL(path, fixture.url).href);
    expect(await page.evaluate(() => Reflect.get(window, "entries"))).toEqual([entry]);
    await expect(page.locator("link[rel=icon]")).toHaveAttribute("href", icon);
  }
});

test("entry failure offers a manual reload without retrying the other application", async ({page}) => {
  await page.goto(fixture.url + "?entry-fail");
  const alert = page.getByRole("alert");
  await expect(alert).toContainText("页面资源加载失败");
  await expect(alert).not.toContainText("private load failure");
  expect(await page.evaluate(() => Reflect.get(window, "entries"))).toEqual(["workshop"]);
  await page.route("**/apps/fixture?tab=recent", (route) =>
    route.fulfill({contentType:"text/html", body:"<h1>Reloaded</h1>"}),
  );
  await alert.getByRole("button", { name: "重新加载" }).click();
  await expect(page.getByRole("heading")).toHaveText("Reloaded");
});

async function monitor(page: Page, missing = false) {
  const requests: string[] = [];
  await page.route("**/art/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    requests.push(path);
    return !missing && path.endsWith(".svg")
      ? route.fulfill({
          contentType: "image/svg+xml",
          body: '<svg xmlns="http://www.w3.org/2000/svg" width="12" height="14"><circle id="base" r="4"/></svg>',
        })
      : route.fulfill({ status: 404, body: "" });
  });
  return requests;
}

test("plain scenes need no artwork, delay decoration and announce a long wait", async ({
  page,
}) => {
  await page.clock.install();
  await page.clock.pauseAt(new Date(Date.now() + 2000));
  const requests = await monitor(page);
  await page.goto(fixture.url + "?delay");
  const status = page.getByRole("status");
  await expect(status).toHaveAttribute("aria-live", "polite");
  await expect(status).toHaveAttribute("aria-busy", "true");
  await expect(status.locator("svg")).toHaveCount(0);
  await page.clock.fastForward(150);
  await expect(status.locator("circle")).toHaveCount(1);
  await expect(status).toContainText("数据准备中，请稍候");
  await page.clock.fastForward(10000);
  await expect(status).toContainText("已等待 10 秒");
  await page.goto(fixture.url + "?double");
  await expect(page.locator("circle")).toHaveCount(2);
  await expect(page.locator("img,video")).toHaveCount(0);
  expect(requests).toEqual([]);
});

test("transfer progress keeps status labels, formatted bytes and bounded percentages", async ({
  page,
}) => {
  await page.goto(fixture.url + "?transfer");
  await expect(page.getByRole("progressbar", { name: "传输" })).toHaveAttribute(
    "aria-valuenow",
    "25",
  );
  await expect(page.getByRole("progressbar", { name: "超出" })).toHaveAttribute(
    "aria-valuenow",
    "100",
  );
  await expect(page.getByRole("status").first()).toContainText(
    "已上传 5 B / 20 B · 25% · 2 B/s",
  );
  await expect(page.getByRole("status").last()).toContainText("服务端处理中…");
});

test("reduced motion uses the fallback poster and video failure returns to it", async ({
  page,
}) => {
  const requests = await monitor(page);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(fixture.url + "?brand");
  const poster = page.locator("picture img");
  await expect
    .poll(() =>
      poster.evaluate((img) => (img as HTMLImageElement).naturalWidth),
    )
    .toBe(12);
  await expect(page.locator("video")).toHaveCount(0);
  expect(requests).not.toContain("/art/clip.webm");
  expect(
    await page
      .locator(".fpl-dial-sweep")
      .evaluate((el) => getComputedStyle(el).animationName),
  ).toBe("none");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await expect.poll(() => requests).toContain("/art/clip.webm");
  await expect(page.locator("video")).toHaveCount(0);
  await expect
    .poll(() =>
      poster.evaluate((img) => (img as HTMLImageElement).naturalWidth),
    )
    .toBe(12);
});

test("missing artwork leaves an accessible status and a plain ring", async ({
  page,
}) => {
  await monitor(page, true);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(fixture.url + "?brand");
  await expect(page.getByRole("status")).toContainText("读取中");
  await expect(page.locator("circle")).toHaveCount(1);
  await expect(page.locator("img,video")).toHaveCount(0);
});

test("boot respects reduced motion and detaches its preference listener on disposal", async ({
  page,
}) => {
  const requests = await monitor(page);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(fixture.url + "?boot");
  await expect(page.locator("img")).toHaveAttribute("src", "/art/poster.svg");
  await expect(page.locator(".fpl-loading-scene")).toHaveAttribute(
    "data-paused",
    "true",
  );
  await page.evaluate(() =>
    (window as unknown as { dispose: () => void }).dispose(),
  );
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  expect(requests).not.toContain("/art/clip.webm");
  await expect(page.locator("video")).not.toHaveAttribute("src", /./);
});

test("hidden boot defers media until visible and pauses after a failed video", async ({
  page,
}) => {
  const requests = await monitor(page);
  await page.addInitScript(() => {
    Object.defineProperty(document, "hidden", {
      configurable: true,
      value: true,
    });
  });
  await page.clock.install();
  await page.clock.pauseAt(new Date(Date.now() + 2000));
  await page.goto(fixture.url + "?boot");
  await page.clock.fastForward(200);
  await expect(page.locator(".fpl-loading-scene")).toHaveAttribute(
    "data-paused",
    "true",
  );
  expect(requests).toEqual([]);
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "hidden");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect.poll(() => requests).toContain("/art/clip.webm");
  await expect(page.locator(".fpl-loading-scene")).toHaveAttribute(
    "data-paused",
    "true",
  );
  await expect(page.locator("video").locator("..")).toHaveAttribute(
    "data-playing",
    "false",
  );
});

test("the embedded scene reads the active host prefix and branding flag at render time", async ({
  page,
}) => {
  const paths: string[] = [];
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.route("**/brand/loading/**", (route) => {
    paths.push(new URL(route.request().url()).pathname);
    return route.fulfill({
      contentType: "image/svg+xml",
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="12" height="14"><circle id="compact" r="4"/></svg>',
    });
  });
  await page.goto(fixture.url + "?core");
  await expect(page.locator("circle")).toHaveCount(2);
  expect(paths).toEqual([]);
  const selectBrand = (enabled: boolean) =>
    page.evaluate(
      (enabled) =>
        (
          window as unknown as { selectBrand: (enabled: boolean) => void }
        ).selectBrand(enabled),
      enabled,
    );
  await selectBrand(true);
  await expect(page.locator("picture img")).toBeVisible();
  await expect.poll(() => paths.length).toBeGreaterThan(0);
  expect(
    paths.every((path) => path.startsWith("/fixture/brand/loading/")),
  ).toBe(true);
  await selectBrand(false);
  await expect(page.locator("circle")).toHaveCount(2);
  await expect(page.locator("video,img")).toHaveCount(0);
});
