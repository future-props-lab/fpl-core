import { test, expect, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "project-management",
    `
 import React from "react"
 import {createRoot} from "react-dom/client"
 import {QueryClient, QueryClientProvider} from "@tanstack/react-query"
 import {ProjectEditorActions,ProjectEditorDialog,ProjectSnapshotCardActions,ProjectSnapshotImportButton,useProjectLibraryController} from "@fpl/project-library/management"
 import {downloadProjectSnapshot} from "@fpl/project-library/collection"
 const client=new QueryClient();
 const root=createRoot(document.getElementById("root"));
 const key=["projects"];
 const log=window.log=[];
 let data={id:"a",title:"旧项目",revision:1};
 const pending=new Map();
 const defer=(name,result)=>new Promise(resolve=>pending.set(name,()=>resolve(result)));
 window.complete=name=>pending.get(name)();
 window.cache=()=>client.getQueryData(key).items;
 window.advance=()=>client.setQueryData(key,{items:[{...data,title:"更新后的项目",revision:3}]});
 window.forget=()=>client.setQueryData(key,{items:[]});
 window.failDownload=()=>{
    const revoked=[];
    URL.revokeObjectURL=url=>revoked.push(url);
    HTMLAnchorElement.prototype.click=()=>{throw Error("blocked")};
    try{downloadProjectSnapshot({blob:new Blob()})}catch(e){return [e.message,document.links.length,revoked.length]}
 };
 function Projects({owner,enabled}){
   const edit=async(project,title)=>{
     log.push([title||"delete",project.revision]);
     if(location.search==="?conflict"&&project.revision===1){
       data={...data,revision:2,title:"其他人改名"};
       throw Error("conflict")
     }
     return defer("edit",{...project,title,revision:project.revision+1})
   };
   const c=useProjectLibraryController({
      owner,enabled,queryKey:key,listProjects:async()=>({items:[data]}),
      renameProject:edit,deleteProject:edit,
      createProject:()=>{log.push("create");return defer("create",data)},
      importSnapshot:file=>{log.push(file.name);return defer("import",{project:data,warnings:[{message:"导入提示"}]})},
      exportSnapshot:()=>{log.push("export");return defer("export",{blob:new Blob(["demo"])})},
      onOpenProject:id=>log.push("open "+id),
      isConflict:e=>e.message==="conflict",errorMessage:e=>e.message,
   });
   window.actions=c;
   const item=c.projectsQuery.data?.items[0];
   return item?<main>
    <button disabled={!enabled} onClick={()=>c.createMutation.mutate()}>新建</button>
    <ProjectEditorActions project={item} onEdit={c.setEditor}/>
    <p>{owner} {item.title}</p>
    <ProjectSnapshotImportButton pending={c.importMutation.isPending} loading={null} onImport={c.importMutation.mutate}/>
    <ProjectSnapshotCardActions project={item} loading={null} exportSnapshot={c.exportMutation}/>
    <output>{c.notice}</output>
    {c.editorProps&&<ProjectEditorDialog {...c.editorProps} noun="工程" deleteDescription="删除不可恢复"/>}
    </main>:<p>载入</p>;
 }
 const show=(owner,enabled=true)=>root.render(<QueryClientProvider client={client}><Projects key={owner} owner={owner} enabled={enabled}/></QueryClientProvider>);
 window.toggleWrite=enabled=>show("A",enabled);
 window.replaceCache=()=>{client.clear();client.setQueryData(key,{items:[data]})};
 window.switchOwner=()=>{
    client.clear();data={id:"b",title:"第二账号",revision:1};show("B");
 };
 show("A");
 `,
  );
});
test.afterAll(async () => fixture?.close());
type Fixture = {
  complete: (name: string) => void;
  cache: () => { id: string }[];
  advance: () => void;
  forget: () => void;
  log: unknown[];
  toggleWrite: (enabled: boolean) => void;
  replaceCache: () => void;
  switchOwner: () => void;
  failDownload: () => unknown[];
  actions: {
    createMutation: { mutate: () => void; isPending: boolean };
    exportMutation: { mutate: (item: unknown) => void };
    setEditor: (editor: unknown) => void;
  };
};
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const log = (page: Page) =>
  page.evaluate(() => (window as unknown as Fixture).log);
const complete = (page: Page, name: string) =>
  page.evaluate((name) => (window as unknown as Fixture).complete(name), name);

test("keyboard navigation, safe initial delete focus and return to opener", async ({
  page,
}) => {
  await page.goto(fixture.url);
  const rename = button(page, "重命名“旧项目”");
  await rename.click();
  const title = page.getByRole("textbox");
  await expect(title).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(button(page, "关闭")).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(button(page, "保存名称")).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(button(page, "关闭")).toBeFocused();
  await title.fill("   ");
  await title.press("Enter");
  await expect(button(page, "保存名称")).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(rename).toBeFocused();
  await button(page, "删除“旧项目”").click();
  await expect(button(page, "取消")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(button(page, "删除“旧项目”")).toBeFocused();
  expect(await log(page)).toEqual([]);
});
for (const rename of [true, false]) {
  test(
    (rename ? "rename" : "delete") +
      " requires explicit conflict review before resubmission",
    async ({ page }) => {
      await page.goto(fixture.url + "?conflict");
      await button(page, rename ? "重命名“旧项目”" : "删除“旧项目”").click();
      const title = page.getByRole("textbox");
      if (rename) await title.fill("我的新标题");
      const submit = button(page, rename ? "保存名称" : "确认删除");
      await submit.click();
      await expect(page.getByRole("alert")).toContainText("其他人改名");
      await expect(submit).toBeDisabled();
      if (rename) await expect(title).toHaveValue("我的新标题");
      await button(page, "使用最新版本").click();
      if (!rename)
        await expect(page.getByRole("heading")).toContainText("其他人改名");
      const attempt = rename ? "我的新标题" : "delete";
      expect(await log(page)).toEqual([[attempt, 1]]);
      await submit.evaluate((el) => {
        (el as HTMLButtonElement).click();
        (el as HTMLButtonElement).click();
      });
      await page.keyboard.press("Escape");
      await page.keyboard.press("Tab");
      await expect(page.getByRole("dialog")).toBeFocused();
      expect(await log(page)).toEqual([
        [attempt, 1],
        [attempt, 2],
      ]);
      await complete(page, "edit");
      await expect(page.getByRole("dialog")).toHaveCount(0);
    },
  );
}
test("late rename cannot dismiss another editor", async ({ page }) => {
  await page.goto(fixture.url);
  await button(page, "重命名“旧项目”").click();
  await button(page, "保存名称").click();
  await page.evaluate(() =>
    (window as unknown as Fixture).actions.setEditor({
      mode: "delete",
      project: { id: "b", title: "另一个项目", revision: 1 },
    }),
  );
  await complete(page, "edit");
  await expect(button(page, "取消")).toBeEnabled();
  await expect(page.getByRole("heading")).toContainText("另一个项目");
});
for (const change of ["advance", "forget"] as const) {
  test(
    "a late rename cannot undo a newer list update: " + change,
    async ({ page }) => {
      await page.goto(fixture.url);
      await button(page, "重命名“旧项目”").click();
      await page.getByRole("textbox").fill("我的修改");
      await button(page, "保存名称").click();
      await page.evaluate(
        (name) => (window as unknown as Fixture)[name](),
        change,
      );
      await complete(page, "edit");
      await expect(page.getByRole("dialog")).toHaveCount(0);
      const cached = await page.evaluate(() =>
        (window as unknown as Fixture).cache(),
      );
      expect(cached).toEqual(
        change === "advance"
          ? [{ id: "a", title: "更新后的项目", revision: 3 }]
          : [],
      );
      expect(await log(page)).toEqual([["我的修改", 1]]);
    },
  );
}
test("same-client replacement suppresses old imports, downloads, navigation and cache writes", async ({
  page,
}) => {
  await page.goto(fixture.url);
  await expect(button(page, "重命名“旧项目”")).toBeVisible();
  const downloads: string[] = [];
  page.on("download", (d) => downloads.push(d.suggestedFilename()));
  await page.getByLabel("选择项目快照压缩包").setInputFiles({
    name: "test.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("demo"),
  });
  await page.evaluate(() => {
    const app = window as unknown as Fixture;
    for (let i = 0; i < 2; i++) {
      app.actions.createMutation.mutate();
      app.actions.exportMutation.mutate(app.cache()[0]);
    }
  });
  await page.evaluate(() => (window as unknown as Fixture).switchOwner());
  await expect(page.getByText("B 第二账号")).toBeVisible();
  for (const name of ["create", "import", "export"]) await complete(page, name);
  expect(
    await page.evaluate(() =>
      (window as unknown as Fixture).cache().map((x) => x.id),
    ),
  ).toEqual(["b"]);
  expect(await log(page)).toEqual(["test.zip", "create", "export"]);
  expect(downloads).toEqual([]);
});
test("same-file import resets input and de-duplicates, failed download releases its URL", async ({
  page,
}) => {
  await page.goto(fixture.url);
  const input = page.getByLabel("选择项目快照压缩包");
  for (let i = 0; i < 2; i++) {
    await input.setInputFiles({
      name: "same.zip",
      mimeType: "application/zip",
      buffer: Buffer.from("same"),
    });
    await expect(input).toBeDisabled();
    await expect(input).toHaveValue("");
    await complete(page, "import");
    await expect(input).toBeEnabled();
  }
  await expect(page.locator("output")).toHaveText("导入提示");
  expect(await log(page)).toEqual(["same.zip", "open a", "same.zip", "open a"]);
  expect(
    await page.evaluate(() => (window as unknown as Fixture).cache()),
  ).toHaveLength(1);
  expect(
    await page.evaluate(() => (window as unknown as Fixture).failDownload()),
  ).toEqual(["blocked", 0, 1]);
});

test("revocation invalidates a pending action, including stale handlers after access returns", async ({
  page,
}) => {
  await page.goto(fixture.url);
  const create = button(page, "新建");
  await create.click();
  await page.evaluate(() => {
    const app = window as unknown as Fixture;
    app.toggleWrite(false);
  });
  await expect(create).toBeDisabled();
  await page.evaluate(() => {
    const app = window as unknown as Fixture;
    app.actions.createMutation.mutate();
    app.toggleWrite(true);
  });
  await expect(create).toBeEnabled();
  await complete(page, "create");
  expect(await log(page)).toEqual(["create"]);
  await create.click();
  await complete(page, "create");
  expect(await log(page)).toEqual(["create", "create", "open a"]);
});

test("replacing the list in the same client retires the pending action before completion", async ({
  page,
}) => {
  await page.goto(fixture.url);
  const create = button(page, "新建");
  await create.click();
  await page.evaluate(() => (window as unknown as Fixture).replaceCache());
  await expect
    .poll(() =>
      page.evaluate(
        () => (window as unknown as Fixture).actions.createMutation.isPending,
      ),
    )
    .toBe(false);
  await complete(page, "create");
  expect(await log(page)).toEqual(["create"]);
  await create.click();
  await complete(page, "create");
  expect(await log(page)).toEqual(["create", "create", "open a"]);
});

for (const cause of ["replacement", "revocation"] as const) {
  test(
    "a " + cause + " retires the draft and the previous opener",
    async ({ page }) => {
      await page.goto(fixture.url);
      const create = button(page, "新建");
      await button(page, "重命名“旧项目”").click();
      const title = page.getByRole("textbox");
      await title.fill("不能带入其他会话的草稿");
      const previous = await page.evaluateHandle(
        () => (window as unknown as Fixture).actions.setEditor,
      );
      if (cause === "replacement") {
        await page.evaluate(() =>
          (window as unknown as Fixture).replaceCache(),
        );
      } else {
        await page.evaluate(() =>
          (window as unknown as Fixture).toggleWrite(false),
        );
        await expect(create).toBeDisabled();
      }
      await expect(page.getByRole("dialog")).toHaveCount(0);
      if (cause === "revocation") {
        await button(page, "删除“旧项目”").click();
        await expect(page.getByRole("dialog")).toHaveCount(0);
        await page.evaluate(() =>
          (window as unknown as Fixture).toggleWrite(true),
        );
        await expect(create).toBeEnabled();
      }
      await button(page, "重命名“旧项目”").click();
      await expect(title).toHaveValue("旧项目");
      await title.fill("新会话草稿");
      await previous.evaluate((setEditor) =>
        setEditor({
          mode: "delete",
          project: { id: "a", title: "旧项目", revision: 1 },
        }),
      );
      await expect(title).toHaveValue("新会话草稿");
      await button(page, "保存名称").click();
      await complete(page, "edit");
      await expect(page.getByRole("dialog")).toHaveCount(0);
      expect(await log(page)).toEqual([["新会话草稿", 1]]);
    },
  );
}
