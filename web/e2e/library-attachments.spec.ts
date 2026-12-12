import { writeFile } from "node:fs/promises";
import { test, expect, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "library-attachments",
    `
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { createFileBrowserAdapter, createLibraryAttachmentPicker } from "@fpl/file-picker";
import { createReadOnlyMedia } from "@fpl/controls/read-only";
import { createBlobHooks } from "@fpl/transfer/react";

const root = createRoot(document.querySelector("#root"));
const events = window.events = [];
let account = "A", writable = true;
const useAccountId = () => account;
function delayed(signal, value) {
  const abort = () => events.push("abort");
  signal.addEventListener("abort", abort);
  return new Promise(resolve => { window.finish = () => { signal.removeEventListener("abort",abort); resolve(value); }; });
}
const items = ["a","b"].map(id => ({
  type:"file", kind:"text", name:id+".txt", key:id, id, size:1,
  source:"core", mimeType:"text/plain", contentUrl:"/"+id
}));
const adapter = {
  id:"fixture",
  forScope(scope) {
    const owner = scope.accountId;
    const scoped = createFileBrowserAdapter({
      scope, id:"fixture", request:async (path,init) => {
        if(init.method==="POST") events.push("zip:"+init.body.get("request_id"));
        throw Error("offline");
      }
    });
    return {
      ...scoped,
      projects:async()=>[],
      browse:async()=>({items,breadcrumbs:[]}),
      request:async (path,{signal})=>{
        events.push(owner+" "+scope.serviceOrigin+path);
        return delayed(signal, new Response(owner));
      },
      importArchive:(file, _, signal)=>scoped.importArchive(file, {source:"core"}, signal),
      exportFolder:(_,signal)=>delayed(signal,new Blob(["zip"]))
    };
  }
};
const { LibraryBrowser, ProductFilePicker } = createLibraryAttachmentPicker({
  adapter, useAccountId, useCanWrite:()=>writable, serviceOrigin:"https://files.example/api"
});
const { useApiBlobUrl } = createBlobHooks({
  readBlob:(path,{signal})=>delayed(signal,new Blob([path]))
});
const { ReadOnlyAssetList } = createReadOnlyMedia({
  useAccountId, useApiBlobUrl,
  LoadingState:({label})=><span>{label}</span>,
  ImagePreview:({alt,size})=><p>{alt} {size}</p>
});
const revoke = URL.revokeObjectURL;
URL.revokeObjectURL = url => { events.push("release"); revoke(url); };
HTMLAnchorElement.prototype.click = function(){ events.push(this.download); };
async function onSelect(items,signal,readFile) {
  for (const item of items) {
    const file = await readFile(item);
    events.push(file.name);
  }
}
window.mount = ([mode,owner,canWrite]) => {
  account = owner;
  writable = canWrite;
  flushSync(()=>root.render(
    mode==="media" || mode==="image"
      ? <ReadOnlyAssetList items={[{id:"x", name:"demo", path:"/"+mode,kind:mode==="image"?"image":"audio"}]} />
      : mode==="button"
        ? <ProductFilePicker onSelect={onSelect} />
        : <LibraryBrowser picker={mode==="picker"} multiple onSelect={onSelect} close={()=>events.push("closed")} />
  ));
};
`,
  );
});
test.afterAll(async () => fixture?.close());
test.beforeEach(async ({ page }) => {
  await page.goto(fixture.url);
});
const mount = (page: Page, mode: string, account = "A", writable = true) =>
  page.evaluate(
    (args) => (window as any).mount(args),
    [mode, account, writable],
  );
const events = (page: Page) =>
  page.evaluate(() => (window as any).events as string[]);
const finish = (page: Page) => page.evaluate(() => (window as any).finish());

test("多选仅使用同一账号和服务的读取端口，切号与撤权丢弃迟到选择", async ({
  page,
}) => {
  await mount(page, "picker");
  const a = page.getByLabel("选择 a.txt", { exact: true });
  const b = page.getByLabel("选择 b.txt", { exact: true });
  const choose = page.getByRole("button", { name: "使用所选素材" });
  await a.click();
  await b.click();
  await choose.click();
  await expect.poll(() => events(page)).toEqual(["A https://files.example/a"]);
  await mount(page, "picker", "B");
  await expect(a).toHaveAttribute("aria-pressed", "false");
  await finish(page);
  await expect
    .poll(() => events(page))
    .toEqual(["A https://files.example/a", "abort"]);
  await a.click();
  await b.click();
  await choose.click();
  await finish(page);
  await expect.poll(() => events(page)).toContain("B https://files.example/b");
  await mount(page, "picker", "B", false);
  await expect(a).toHaveAttribute("aria-pressed", "false");
  await finish(page);
  await expect(choose).toBeDisabled();
  await expect
    .poll(() => events(page))
    .toEqual([
      "A https://files.example/a",
      "abort",
      "B https://files.example/a",
      "a.txt",
      "B https://files.example/b",
      "abort",
    ]);
  await mount(page, "button", "B");
  await page.getByRole("button", { name: "选择素材", exact: true }).click();
  await a.click();
  await choose.click();
  await finish(page);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect.poll(async () => (await events(page)).at(-1)).toBe("a.txt");
  await mount(page, "button", "B", false);
  await expect(page.getByRole("button", { name: "选择素材" })).toHaveCount(0);
});

test("同一 ZIP 可重选并沿用未知回执，账号隔离且取消导出不下载", async ({
  page,
}, info) => {
  const path = info.outputPath("sample.zip");
  await writeFile(path, "fixture");
  const zip = page.getByLabel("选择 ZIP 归档");
  const upload = async (account: string) => {
    await mount(page, "manager", account);
    await expect(page.getByLabel("预览 a.txt", { exact: true })).toBeVisible();
    await zip.setInputFiles(path);
    await expect(page.getByText(/offline/)).toBeVisible();
    await expect(zip).toHaveValue("");
  };
  await upload("A");
  await upload("A");
  await upload("B");
  const [first, retry, other] = await events(page);
  expect(first).toMatch(/^zip:.+/);
  expect(retry).toEqual(first);
  expect(other).toMatch(/^zip:.+/);
  expect(other).not.toEqual(first);
  const download = async () => {
    await page.locator('summary[aria-label="更多操作"]').click();
    await page.getByRole("menuitem", { name: "导出工坊文件" }).click();
  };
  await download();
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await finish(page);
  await expect(page.getByText(/操作已取消/)).toBeVisible();
  expect(await events(page)).toEqual([first, retry, other, "abort"]);
  await download();
  await finish(page);
  await expect
    .poll(async () => (await events(page)).slice(-2))
    .toEqual(["workshop-files.zip", "release"]);
  await mount(page, "manager", "B", false);
  await expect(zip).toBeDisabled();
});

test("只读素材同 ID 更换来源或账号清除预览并释放下载地址", async ({ page }) => {
  await mount(page, "media");
  const preview = page.getByRole("button", { name: /demo/ });
  await preview.click();
  await expect(page.getByText("正在加载素材…")).toBeVisible();
  await mount(page, "media", "B");
  await expect.poll(() => events(page)).toEqual(["abort"]);
  await finish(page);
  await expect(page.locator("audio")).toHaveCount(0);
  await preview.click();
  await expect(page.getByText("正在加载素材…")).toBeVisible();
  await finish(page);
  await expect(page.getByText("下载素材")).toHaveAttribute("href", /^blob:/);
  await mount(page, "image", "B");
  await expect.poll(() => events(page)).toContain("release");
  await expect(page.locator("article")).toHaveCount(0);
  await preview.click();
  await expect(page.getByText("demo 1280")).toBeVisible();
  await expect(page.getByText("下载原图")).toHaveAttribute("href", "/image");
  await mount(page, "image", "");
  await expect(preview).toHaveCount(0);
});
