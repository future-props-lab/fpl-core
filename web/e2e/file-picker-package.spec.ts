import { test, expect } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import { resolve } from "node:path";
import { build } from "esbuild";

const web = resolve(import.meta.dirname, "..");

// Unpack both real packages beside an independent consumer. No Vite aliases or
// source imports here: a second, bundled editor context would allow early close.
async function consumer() {
  const parent = resolve(web, ".local");
  await mkdir(parent, { recursive: true });
  const directory = await mkdtemp(resolve(parent, "picker-consumer-"));
  try {
    for (const name of ["editor-session", "file-picker"]) {
      const cwd = resolve(web, "../packages/js/design", name);
      // The test runner sets NODE_ENV=test, but the independent consumer loads production React.
      execFileSync("npm", ["run", "build"], {
        cwd,
        env: { ...process.env, NODE_ENV: "production" },
      });
      const archive = execFileSync(
        "npm",
        [
          "pack",
          "--ignore-scripts",
          "--silent",
          "--pack-destination",
          directory,
        ],
        { cwd, encoding: "utf8" },
      ).trim();
      const target = resolve(directory, "node_modules/@fpl", name);
      await mkdir(target, { recursive: true });
      execFileSync("tar", [
        "-xzf",
        resolve(directory, archive),
        "-C",
        target,
        "--strip-components=1",
      ]);
    }
    const result = await build({
      stdin: {
        resolveDir: directory,
        loader: "tsx",
        contents: `
      import {createRoot} from "react-dom/client";
      import {ProductFilePicker,SharedFileBrowser} from "@fpl/file-picker";
      import {EditorSessionProvider,closeEditorSession,editorSessionScope} from "@fpl/editor-session";
      const scope = editorSessionScope("consumer","owner");
      const state = {closed:0,chosen:"",aborted:false,windowClosed:0,hostClosed:0};
      window.close=()=>{state.windowClosed++};
      window.state=state;
      window.closeEditor=async()=> {
        try { await closeEditorSession(scope); return "closed" }
        catch(error) {return error.message}
      };
      const port={
        inspect:async()=>({supported:true,serviceScope:"consumer"}),
        poll:async input=>{
          if(input.close && input.saved) state.closed++;
          return {phase:"idle",operation:""};
        }
      };
      const adapter={
        id:"consumer",
        request:async()=>new Response("payload"),
        projects:async()=>[],
        browse:async()=>({breadcrumbs:[],items:[{
          key:"item",id:"item",name:"sample.txt",source:"application",type:"file",kind:"text",mimeType:"text/plain",size:7,contentUrl:"/sample"
        }]}),
        upload:async()=>{}
      };
      async function choose(file,signal){
        state.chosen=file.name+" "+await file.text();
        await new Promise((_,reject)=>signal.addEventListener("abort",()=>{
          state.aborted=true;
          reject(signal.reason);
        },{once:true}));
      }
      const root=createRoot(document.getElementById("root"));
      window.mountEmbedded=(picker,withClose)=>root.render(
        <EditorSessionProvider application="consumer" scope={scope} port={port}>
          <SharedFileBrowser adapter={adapter} picker={picker} close={withClose?()=>{state.hostClosed++}:undefined}/>
        </EditorSessionProvider>
      );
      root.render(
        <EditorSessionProvider application="consumer" scope={scope} port={port}>
          <ProductFilePicker adapter={adapter} onChoose={choose}/>
        </EditorSessionProvider>
      );
      `,
      },
      bundle: true,
      write: false,
      jsx: "automatic",
      format: "iife",
      define: { "process.env.NODE_ENV": '"production"' },
    });
    return result.outputFiles[0].text;
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
}

test("打包后的选择器在 onChoose 等待时阻止编辑会话关闭，取消后解除阻止", async ({
  page,
}) => {
  const script = await consumer();
  await page.route("http://127.0.0.1:19885/**", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: '<!doctype html><div id="root"></div>',
    }),
  );
  await page.goto("http://127.0.0.1:19885/");
  await page.addScriptTag({ content: script });
  await page.getByRole("button", { name: "选择素材", exact: true }).click();
  // The package must carry the base layout and picker overrides without host CSS.
  await expect(page.locator(".file-items article")).toHaveCSS(
    "display",
    "flex",
  );
  await expect(page.locator(".file-asset-collection")).toHaveCSS(
    "display",
    "grid",
  );
  await expect(page.locator(".file-browser-controls")).toHaveCSS(
    "border-radius",
    "9px",
  );
  await expect(page.locator(".file-browser")).toHaveCSS("box-shadow", "none");
  await page.getByRole("button", { name: "选择 sample.txt" }).click();
  await page.getByRole("button", { name: "使用所选素材" }).click();
  const state = () => page.evaluate(() => (window as any).state);
  const close = () => page.evaluate(() => (window as any).closeEditor());
  await expect
    .poll(async () => (await state()).chosen)
    .toBe("sample.txt payload");
  expect(await close()).toContain("文件仍在传输或处理中");
  expect((await state()).closed).toBe(0);
  await page.getByRole("status").getByRole("button", { name: "取消" }).click();
  await expect(
    page.getByRole("button", { name: "使用所选素材" }),
  ).toBeEnabled();
  expect((await state()).aborted).toBe(true);
  expect(await close()).toBe("closed");
  expect((await state()).closed).toBe(1);
});

test("实际包关闭选择器只调用宿主，显式取消在途导入后可重新打开", async ({
  page,
}) => {
  const script = await consumer();
  await page.route("http://127.0.0.1:19885/**", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: '<!doctype html><div id="root"></div>',
    }),
  );
  await page.goto("http://127.0.0.1:19885/");
  await page.addScriptTag({ content: script });
  const state = () => page.evaluate(() => (window as any).state);
  await page.getByRole("button", { name: "选择素材", exact: true }).click();
  await page.getByRole("button", { name: "关闭素材选择", exact: true }).click();
  expect((await state()).windowClosed).toBe(0);
  await expect(
    page.getByRole("dialog", { name: "选择素材", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "选择素材", exact: true }).click();
  await page.getByRole("button", { name: "选择 sample.txt" }).click();
  await page.getByRole("button", { name: "使用所选素材" }).click();
  await expect
    .poll(async () => (await state()).chosen)
    .toBe("sample.txt payload");
  await page.getByRole("button", { name: "关闭素材选择", exact: true }).click();
  await expect.poll(async () => (await state()).aborted).toBe(true);
  expect((await state()).windowClosed).toBe(0);
  await expect(
    page.getByRole("dialog", { name: "选择素材", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "选择素材", exact: true }).click();
  await page
    .locator(".browser-picker-footer")
    .getByRole("button", { name: "取消", exact: true })
    .click();
  await expect(
    page.getByRole("dialog", { name: "选择素材", exact: true }),
  ).toHaveCount(0);
  expect(await page.evaluate(() => (window as any).closeEditor())).toBe(
    "closed",
  );
});

test("实际包嵌入选择器没有close时不显示关闭，有close时仅请求宿主关闭", async ({
  page,
}) => {
  const script = await consumer();
  await page.route("http://127.0.0.1:19885/**", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: '<!doctype html><div id="root"></div>',
    }),
  );
  await page.goto("http://127.0.0.1:19885/");
  await page.addScriptTag({ content: script });
  for (const [picker, withClose] of [
    [true, false],
    [false, true],
    [true, true],
  ]) {
    await page.evaluate(
      ([picker, withClose]) => (window as any).mountEmbedded(picker, withClose),
      [picker, withClose],
    );
    const button = page.getByRole("button", {
      name: "关闭素材选择",
      exact: true,
    });
    await expect(button).toHaveCount(picker && withClose ? 1 : 0);
    if (picker && withClose) await button.click();
  }
  expect(await page.evaluate(() => (window as any).state.hostClosed)).toBe(1);
  expect(await page.evaluate(() => (window as any).state.windowClosed)).toBe(0);
});
