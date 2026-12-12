import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "responsive-image",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { createBlobHooks } from "@fpl/transfer/react";
    import { createResponsiveImage, createImagePreview } from "@fpl/responsive-image";

    const mode = location.search.slice(1);
    const report = window.report = {reads: [], aborts: [], revoked: [], listeners: 0};
    const revoke = URL.revokeObjectURL.bind(URL);
    URL.revokeObjectURL = url => { report.revoked.push(url); revoke(url); };
    const ResponsiveImage = createResponsiveImage({
      base: "/app/",
      programAsset: path => "/app" + path,
      variants: {"/brand/mark": {64: "/small.svg", 128: "/large.svg"}}
    });
    const {useApiBlobUrl} = createBlobHooks({
      async readBlob(path,{signal}) {
        report.reads.push(path);
        signal.addEventListener("abort",()=>report.aborts.push(path));
        if(mode==="wait" && path.includes("/slow/")) await new Promise(resolve=>window.release=resolve);
        if(mode==="fail" && path.includes("/thumbnail")) throw Error("preview unavailable");
        if(mode==="decode" && report.reads.length===1) return new Blob(["broken"],{type:"image/png"});
        return new Blob(['<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>'],{type:"image/svg+xml"});
      }
    });
    const ImagePreview=createImagePreview({
      useApiBlobUrl,ResponsiveImage,
      LoadingState:()=> <span>正在加载</span>,
      subscribeReady(notify){
        report.listeners++;
        window.addEventListener("ready",notify);
        return ()=>{ report.listeners--;window.removeEventListener("ready",notify) };
      }
    });
    const root = createRoot(document.getElementById("root"));
    window.show = id => root.render(
      mode==="public"
      ? <ResponsiveImage src="/app/brand/mark" alt="标记" width={80} sizes="77px" />
      : <div style={{marginTop:mode==="wait"?3000:0,width:120,height:100}}>
        <ImagePreview src={"/v1/files/"+id+"/content"} alt={id}/>
      </div>
    );
    window.hide = () => root.unmount();
    window.show(mode==="wait"?"slow":"first");
    `,
  );
});
test.afterAll(async () => fixture?.close());

type Fixture = Window & {
  report: {
    reads: string[];
    aborts: string[];
    revoked: string[];
    listeners: number;
  };
  show(id: string): void;
  hide(): void;
  release(): void;
};
const report = (page: Page) =>
  page.evaluate(() => (window as unknown as Fixture).report);

test("public variants respect caller sizes without entering authenticated transport", async ({
  page,
}) => {
  await page.route("**/app/*.svg", (route) =>
    route.fulfill({
      contentType: "image/svg+xml",
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>',
    }),
  );
  await page.goto(fixture.url + "?public");
  const image = page.getByAltText("标记");
  await expect(image).toHaveAttribute("data-load-state", "ready");
  await expect(image).toHaveAttribute("src", "/app/large.svg");
  await expect(image).toHaveAttribute(
    "srcset",
    "/app/small.svg 64w, /app/large.svg 128w",
  );
  await expect(image).toHaveAttribute("sizes", "77px");
  await expect(image).toHaveAttribute("loading", "lazy");
  expect((await report(page)).reads).toEqual([]);
});

test("a failed thumbnail only retries or reads the original on demand", async ({
  page,
}) => {
  await page.goto(fixture.url + "?fail");
  await expect(page.getByRole("alert")).toBeVisible();
  expect((await report(page)).reads).toEqual([
    "/v1/files/first/thumbnail?size=640&preview_retry=0",
  ]);
  await page.getByRole("button", { name: "重试" }).click();
  await expect.poll(async () => (await report(page)).reads.length).toBe(2);
  await page.getByRole("button", { name: "查看原图" }).click();
  await expect(page.getByAltText("first")).toHaveAttribute(
    "data-load-state",
    "ready",
  );
  expect((await report(page)).reads).toEqual([
    "/v1/files/first/thumbnail?size=640&preview_retry=0",
    "/v1/files/first/thumbnail?size=640&preview_retry=1",
    "/v1/files/first/content?preview_retry=1",
  ]);
});

test("visibility gates reads, a replacement aborts stale work and unmount releases its URL", async ({
  page,
}) => {
  await page.goto(fixture.url + "?wait");
  const host = page.locator(".fpl-image-preview");
  await expect(host).toBeAttached();
  expect((await report(page)).reads).toEqual([]);
  await host.scrollIntoViewIfNeeded();
  await expect(page.getByText("正在加载")).toBeVisible();
  await page.evaluate(() => (window as unknown as Fixture).show("next"));
  const image = page.getByAltText("next");
  await expect(image).toHaveAttribute("data-load-state", "ready");
  const url = await image.getAttribute("src");
  expect((await report(page)).aborts).toEqual([
    "/v1/files/slow/thumbnail?size=640&preview_retry=0",
  ]);
  await page.evaluate(async () => {
    (window as unknown as Fixture).release();
    await new Promise(requestAnimationFrame);
  });
  await expect(image).toHaveAttribute("src", url!);
  await page.evaluate(() => (window as unknown as Fixture).hide());
  await expect.poll(async () => (await report(page)).revoked).toEqual([url]);
});

test("host readiness retries a decode failure and removes the listener after success", async ({
  page,
}) => {
  await page.goto(fixture.url + "?decode");
  await expect(page.getByRole("alert")).toBeVisible();
  await expect.poll(async () => (await report(page)).listeners).toBe(1);
  await page.evaluate(() => window.dispatchEvent(new Event("ready")));
  await expect(page.getByAltText("first")).toHaveAttribute(
    "data-load-state",
    "ready",
  );
  await expect.poll(async () => (await report(page)).listeners).toBe(0);
  await page.evaluate(() => window.dispatchEvent(new Event("ready")));
  expect((await report(page)).reads).toHaveLength(2);
});
