import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "project-creation",
    `
import React from "react";
import "@fpl/theme/base.css";
import "@fpl/controls/workshop-shell.css";
import {createRoot} from "react-dom/client";
import {QueryClient, QueryClientProvider} from "@tanstack/react-query";
import {useProjectLibraryController, ProjectCreateRecovery} from "@fpl/project-library/management";
const root = createRoot(document.getElementById("root"));
const client = new QueryClient();
const key = ["projects"];
const row = {id:"p", revision:0, title:"initial"};
const calls = window.calls = [];
const delay = name => new Promise(resolve => {window[name] = resolve});
const mode = location.search.slice(1);
let reads = 0;
function Projects({enabled}) {
  const c = useProjectLibraryController({
    queryKey:key, owner:"owner", enabled,
    listProjects:async ({signal})=>{
      if (mode === "loading") {
        signal.addEventListener("abort",()=>calls.push("aborted"));
        await delay("list");
      }
      return {items:[]};
    },
    createProject:{
      prepare:(_,id)=>{
        return async ()=>{
          const first = !calls.includes(id);
          calls.push(id);
          if ((mode === "stop-first" && first) || (mode === "stop-retry" && calls.length === 2))
            throw Object.assign(new Error("stopping"), {status:409, problem:{code:"application_stopping"}});
          if (mode === "conflict" && !first)
            throw Object.assign(new Error("different request"), {status:409, problem:{code:"operation_conflict"}});
          if (mode === "loading" || mode === "navigation") return row;
          if (mode === "delete-first") {
            await delay("write");
            return row;
          }
          if (first) {
            if (mode === "missing") return {};
            throw new TypeError("response lost");
          }
          if (mode === "late" || mode === "delete-replay") await delay("write");
          return row;
        };
      },
      reload:async id=>{
        calls.push("read "+id);
        if (mode === "deleted") throw {status:404};
        if (mode === "wrong" && ++reads === 1) return {...row,id:"other"};
        if (mode === "delayed-read" || mode === "delete-during-read") await delay("read");
        return {...row,revision:2,title:"changed"};
      },
    },
    deleteProject:async item=>calls.push("delete "+item.id),
    onOpenProject:id=>{
      if (mode === "navigation") throw Error("navigation failed");
      calls.push("open "+id);
    },
    errorMessage:e=>e.message, isConflict:()=>false,
  });
  const create = c.createMutation;
  window.create = create;
  return <main className="workshop-projects-page">
    <button onClick={()=>{create.mutate();create.mutate()}} disabled={!enabled || create.isPending || create.needsReview}>新建</button>
    <ProjectCreateRecovery create={create} />
    {mode.startsWith("delete-") && c.projectsQuery.data?.items.map(item=>
      <button key={item.id} onClick={()=>c.setEditor({mode:"delete",project:item})}>删除</button>)}
    {c.editorProps && <button onClick={c.editorProps.onSubmit}>确认删除</button>}
    <output>{c.notice}</output>
    <ul>{c.projectsQuery.data?.items.map(item=><li key={item.id}>{item.title}</li>)}</ul>
  </main>;
}
window.replace=()=>{client.clear();client.setQueryData(key,{items:[]})};
window.clearCache=()=>client.clear();
window.advance=(id="p")=>client.setQueryData(key,{items:[{...row,id,revision:3,title:"newer"}]});
window.show=enabled=>root.render(<QueryClientProvider client={client}><Projects enabled={enabled}/></QueryClientProvider>);
window.show(true);
    `,
  );
});
test.afterAll(async () => fixture?.close());

type App = {
  calls: string[];
  list: () => void;
  write: () => void;
  read: () => void;
  replace: () => void;
  clearCache: () => void;
  advance: (id?: string) => void;
  show: (enabled: boolean) => void;
  create: { retry: () => void; abandon: () => void };
};
const calls = (page: Page) =>
  page.evaluate(() => (window as unknown as App).calls);
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
async function start(page: Page, mode: string) {
  await page.goto(fixture.url + "?" + mode);
  await button(page, "新建").click();
}

test("a pending first list read cannot replace the newly created row", async ({
  page,
}) => {
  await start(page, "loading");
  await expect(page.getByRole("listitem")).toHaveText("initial");
  await page.evaluate(() => (window as unknown as App).list());
  expect((await calls(page)).slice(1)).toEqual(["aborted", "open p"]);
  await expect(page.getByRole("listitem")).toHaveText("initial");
});

test("a malformed receipt requires explicit retry and respects an already newer cache", async ({
  page,
}) => {
  await start(page, "missing");
  await expect(button(page, "新建")).toBeDisabled();
  await page.evaluate(() => (window as unknown as App).advance());
  await expect(page.getByRole("listitem")).toHaveText("newer");
  await button(page, "重试上次创建").click();
  await expect(button(page, "新建")).toBeEnabled();
  const log = await calls(page);
  expect(log).toEqual([log[0], log[0], "read p", "open p"]);
  await expect(page.getByRole("listitem")).toHaveText("newer");
});

test("a mismatched GET only offers another GET, never a new POST", async ({
  page,
}) => {
  await start(page, "wrong");
  await button(page, "重试上次创建").click();
  await button(page, "重新读取项目").click();
  await expect(page.getByRole("listitem")).toHaveText("changed");
  const log = await calls(page);
  expect(log).toEqual([log[0], log[0], "read p", "read p", "open p"]);
});

test("an expired creation cannot restore a deleted project", async ({
  page,
}) => {
  await start(page, "deleted");
  await button(page, "重试上次创建").click();
  await expect(page.locator("output")).toContainText("已删除");
  await expect(page.getByRole("listitem")).toHaveCount(0);
  expect(await calls(page)).not.toContain("open p");
  await expect(button(page, "新建")).toBeEnabled();
});

test("a rejected stop-time replay retains the unresolved operation without an automatic retry", async ({
  page,
}) => {
  await start(page, "stop-retry");
  await button(page, "重试上次创建").click();
  await expect(button(page, "重试上次创建")).toBeEnabled();
  await expect(button(page, "新建")).toBeDisabled();
  const [id] = await calls(page);
  expect(await calls(page)).toEqual([id, id]);
  await button(page, "重试上次创建").click();
  await expect(page.getByRole("listitem")).toHaveText("changed");
  expect(await calls(page)).toEqual([id, id, id, "read p", "open p"]);
});

test("a rejected first attempt and a mismatched request are definitive", async ({
  page,
}) => {
  await start(page, "stop-first");
  await expect(page.locator("output")).toHaveText("stopping");
  await expect(button(page, "重试上次创建")).toHaveCount(0);
  await start(page, "conflict");
  await button(page, "重试上次创建").click();
  await expect(page.locator("output")).toHaveText("different request");
  await expect(button(page, "重试上次创建")).toHaveCount(0);
  await expect(button(page, "新建")).toBeEnabled();
});

test("an earlier retry cannot read under a new permission lifetime", async ({
  page,
}) => {
  await start(page, "late");
  await button(page, "重试上次创建").click();
  await expect(button(page, "放弃重试")).toBeDisabled();
  await page.evaluate(() => (window as unknown as App).show(false));
  await expect(button(page, "放弃重试")).toHaveCount(0);
  await page.evaluate(() => (window as unknown as App).show(true));
  await button(page, "新建").click();
  await page.evaluate(() => (window as unknown as App).write());
  const log = await calls(page);
  expect(log).toHaveLength(3);
  expect(log[0]).toBe(log[1]);
  expect(log[2]).not.toBe(log[1]);
  await expect(button(page, "重试上次创建")).toBeEnabled();
});

test("replacing a query while reloading retires the pending result", async ({
  page,
}) => {
  await start(page, "delayed-read");
  await button(page, "重试上次创建").click();
  await expect.poll(() => calls(page)).toContain("read p");
  await page.evaluate(() => {
    const app = window as unknown as App;
    app.replace();
    app.read();
  });
  await expect(button(page, "新建")).toBeEnabled();
  await expect(page.getByRole("listitem")).toHaveCount(0);
  expect(await calls(page)).not.toContain("open p");
});

test("clearing the cache during recovery retires the read without a render-phase update", async ({
  page,
}) => {
  const warnings: string[] = [];
  page.on("console", (message) => {
    if (message.type() === "error" || message.type() === "warning")
      warnings.push(message.text());
  });
  await start(page, "delayed-read");
  await button(page, "重试上次创建").click();
  await expect.poll(() => calls(page)).toContain("read p");
  await page.evaluate(() => {
    const app = window as unknown as App;
    app.clearCache();
    app.read();
  });
  await expect(button(page, "新建")).toBeEnabled();
  await expect(button(page, "放弃重试")).toHaveCount(0);
  expect(await calls(page)).not.toContain("open p");
  await button(page, "新建").click();
  await expect(button(page, "重试上次创建")).toBeEnabled();
  expect(
    warnings.filter((text) => /while rendering|update depth/i.test(text)),
  ).toEqual([]);
});

test("navigation errors after confirmed writes never turn into a replay", async ({
  page,
}) => {
  await start(page, "navigation");
  await expect(page.locator("output")).toHaveText("navigation failed");
  await expect(button(page, "重试上次创建")).toHaveCount(0);
  await button(page, "新建").click();
  const log = await calls(page);
  expect(log).toHaveLength(2);
  expect(log[0]).not.toBe(log[1]);
});

for (const stage of [
  "first",
  "replay",
  "before-read",
  "during-read",
  "unrelated",
]) {
  test(`a concurrent delete cannot be undone by creation (${stage})`, async ({
    page,
  }) => {
    const pauseRead = !["first", "replay"].includes(stage);
    await start(page, pauseRead ? "delete-during-read" : "delete-" + stage);
    if (stage !== "first") {
      await button(page, "重试上次创建").waitFor();
      if (stage === "before-read")
        await page.evaluate(() => (window as unknown as App).advance());
      await button(page, "重试上次创建").click();
    }
    if (pauseRead) await expect.poll(() => calls(page)).toContain("read p");
    else
      await page.waitForFunction(
        () => typeof (window as unknown as App).write === "function",
      );
    if (stage !== "before-read")
      await page.evaluate(
        (id) => (window as unknown as App).advance(id),
        stage === "unrelated" ? "other" : "p",
      );
    await button(page, "删除").click();
    await button(page, "确认删除").click();
    await expect(page.getByRole("listitem")).toHaveCount(0);
    await page.evaluate((reading) => {
      const app = window as unknown as App;
      if (reading) app.read();
      else app.write();
    }, pauseRead);
    await expect(button(page, "新建")).toBeEnabled();
    if (stage === "unrelated") {
      await expect(page.getByRole("listitem")).toHaveText("changed");
      expect(await calls(page)).toContain("open p");
    } else {
      await expect(page.getByRole("listitem")).toHaveCount(0);
      await expect(page.locator("output")).toContainText("已删除");
      expect(await calls(page)).not.toContain("open p");
    }
  });
}

test.describe("touch projects page", () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });
  test("creation feedback leaves room for both actions", async ({ page }) => {
    await start(page, "missing");
    await expect(page.getByRole("alert")).toBeVisible();
    for (const name of ["新建", "重试上次创建", "放弃重试"]) {
      const area = await button(page, name).boundingBox();
      expect(area!.height).toBeGreaterThanOrEqual(44);
      expect(area!.height).toBeLessThan(64);
      expect(area!.x + area!.width).toBeLessThanOrEqual(390);
    }
  });
});
