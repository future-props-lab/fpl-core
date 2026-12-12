import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "project-library",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
    import { createProjectLibrary } from "@fpl/project-library";

    const client = new QueryClient();
    const root = createRoot(document.getElementById("root"));
    const mode = location.search.slice(1);
    const pending = new Map();
    const report = window.report = { reads: [], aborted: [], created: [], revoked: [], opens: [], actions: [] };
    const url = URL.createObjectURL.bind(URL);
    const revoke = URL.revokeObjectURL.bind(URL);
    URL.createObjectURL = blob => {
      const value = url(blob);
      report.created.push(value);
      return value;
    };
    URL.revokeObjectURL = value => { report.revoked.push(value); revoke(value); };
    const image = () => new Blob(['<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>'], {type:"image/svg+xml"});
    let owner = null;
    const { ProjectLibraryCard } = createProjectLibrary({
      useAccountId: () => owner,
      relativeTime: () => "刚刚",
      async readBlob(path, { signal }) {
        const key = owner + path;
        report.reads.push(key);
        signal.addEventListener("abort", () => report.aborted.push(key));
        if (mode === "failed") throw Error("missing");
        if (path.endsWith("skip")) return new Blob(["ignored"], {type:"text/plain"});
        if (mode === "wait" || mode === "frame") await new Promise(resolve => pending.set(key, resolve));
        return image();
      },
    });
    window.release = key => pending.get(key)();
    window.show = (id, count) => {
      owner = id;
      root.render(<QueryClientProvider client={client}>
        {Array.from({length:count}, (_, i) =>
          <ProjectLibraryCard key={i} cover="canvas" coverTitle="画布" onOpen={() => report.opens.push(i)}
            renderPreview={mode === "fallback" ? async () => { throw Error("no frame"); } : undefined}
            project={{id:String(i),title:"项目"+i,preview:{kind:"image",version:"1",urls:mode==="fallback"?["/skip","/ok"]:[mode==="frame"?"/preview/frame/"+i:"/"+i]}}}>
            <button onClick={() => report.actions.push(i)}>项目操作</button>
          </ProjectLibraryCard>)}
      </QueryClientProvider>);
    };
    window.show("a", mode === "wait" || mode === "frame" ? 6 : 1);
  `,
  );
});
test.afterAll(async () => fixture?.close());

type Fixture = Window & {
  show: (owner: string | null, count: number) => void;
  release: (key: string) => void;
  report: {
    reads: string[];
    aborted: string[];
    created: string[];
    revoked: string[];
    opens: number[];
    actions: number[];
  };
};
const report = (page: Page) =>
  page.evaluate(() => (window as unknown as Fixture).report);
const show = (page: Page, owner: string | null, count: number) =>
  page.evaluate(
    ({ owner, count }) => (window as unknown as Fixture).show(owner, count),
    { owner, count },
  );

test("failed preview leaves the keyboard open action separate from project actions", async ({
  page,
}) => {
  await page.goto(fixture.url + "?failed");
  await expect(page.getByText("暂无内容预览")).toBeVisible();
  await expect.poll(async () => (await report(page)).reads).toEqual(["a/0"]);
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "打开 项目0" })).toBeFocused();
  await page.keyboard.press("Enter");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "项目操作" })).toBeFocused();
  await page.keyboard.press("Space");
  expect(await report(page)).toMatchObject({
    opens: [0],
    actions: [0],
    reads: ["a/0"],
  });
});

test("failed render skips non-image candidates and releases the URL after unmount", async ({
  page,
}) => {
  await page.goto(fixture.url + "?fallback");
  await expect(page.getByRole("img")).toBeVisible();
  const { reads, created } = await report(page);
  expect(reads).toEqual(["a/skip", "a/ok"]);
  expect(created).toHaveLength(1);
  await show(page, null, 0);
  await expect.poll(async () => (await report(page)).revoked).toEqual(created);
});

test("unmount removes queued reads and late account results never replace the new image", async ({
  page,
}) => {
  await page.goto(fixture.url + "?wait");
  await expect(page.getByRole("button", { name: /打开 项目/ })).toHaveCount(6);
  await expect.poll(async () => (await report(page)).reads.length).toBe(4);
  const keys = (await report(page)).reads;
  await show(page, "b", 1);
  await expect.poll(async () => (await report(page)).aborted.length).toBe(4);
  await page.evaluate(
    (key) => (window as unknown as Fixture).release(key),
    keys[0],
  );
  await expect
    .poll(async () => (await report(page)).reads)
    .toEqual([...keys, "b/0"]);
  await page.evaluate(() => (window as unknown as Fixture).release("b/0"));
  await expect(page.getByRole("img")).toBeVisible();
  await page.evaluate(
    (keys) =>
      keys.forEach((key) => (window as unknown as Fixture).release(key)),
    keys.slice(1),
  );
  await show(page, null, 1);
  await expect(page.getByRole("img")).toHaveCount(0);
  await expect.poll(async () => (await report(page)).revoked.length).toBe(1);
  const result = await report(page);
  expect(result.reads).toEqual([...keys, "b/0"]);
  expect(result.created).toEqual(result.revoked);
});

test("frame reads run one at a time and unmount removes queued frames", async ({
  page,
}) => {
  await page.goto(fixture.url + "?frame");
  await expect(page.getByRole("button", { name: /打开 项目/ })).toHaveCount(6);
  await expect.poll(async () => (await report(page)).reads.length).toBe(1);
  const [first] = (await report(page)).reads;
  await page.evaluate(
    (key) => (window as unknown as Fixture).release(key),
    first,
  );
  await expect(page.getByRole("img")).toBeVisible();
  const { reads } = await report(page);
  expect(reads).toHaveLength(2);
  await show(page, null, 0);
  await expect
    .poll(async () => (await report(page)).aborted)
    .toEqual([reads[1]]);
  await page.evaluate(
    (key) => (window as unknown as Fixture).release(key),
    reads[1],
  );
  await expect(page.getByRole("img")).toHaveCount(0);
  expect((await report(page)).reads).toEqual(reads);
});
