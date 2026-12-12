import { expect, test } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { build } from "esbuild";

const web = resolve(import.meta.dirname, "..");
let script: string;
let css: string;

// Exercise the tarball's public subpaths without Vite aliases or the controls barrel.
test.beforeAll(async () => {
  const parent = resolve(web, ".local");
  await mkdir(parent, { recursive: true });
  const cwd = await mkdtemp(resolve(parent, "workshop-controls-"));
  try {
    const archive = execFileSync(
      "npm",
      ["pack", "--silent", "--ignore-scripts", "--pack-destination", cwd],
      {
        cwd: resolve(web, "../packages/js/design/controls"),
        encoding: "utf8",
      },
    ).trim();
    const destination = resolve(cwd, "node_modules/@fpl/controls");
    await mkdir(destination, { recursive: true });
    execFileSync("tar", [
      "-xf",
      resolve(cwd, archive),
      "-C",
      destination,
      "--strip-components=1",
    ]);
    await writeFile(
      resolve(cwd, "app.tsx"),
      `
      import { useState } from "react";
      import { createRoot } from "react-dom/client";
      import { createWorkshopChrome } from "@fpl/controls/workshop-chrome";
      import { createReadOnlyPages } from "@fpl/controls/read-only";

      function Toggle() {
        return <button onClick={() => document.body.dataset.theme = "dark"}>深色</button>;
      }
      const chrome = createWorkshopChrome(Toggle);
      const { WorkshopAppChrome } = chrome;
      const { ReadOnlyCollection, ReadOnlyPage, ReadOnlyWorkshopLibrary } =
        createReadOnlyPages({ ...chrome, LoadingState: ({label, variant}) =>
          <div role="status" data-variant={variant}>{label}</div> });
      const items = [{id:"one", title:"Alpha", description:"示例"}, {id:"two", title:"Beta"}];
      function App() {
        const [mode, setMode] = useState("start");
        const [id, open] = useState("");
        if (id) return <ReadOnlyPage title={id} onBack={() => open("")}>项目正文</ReadOnlyPage>;
        if (mode === "start") return <WorkshopAppChrome title="工坊" description="测试"
          actions={<button onClick={()=>setMode("ready")}>打开列表</button>} />;
        if (mode === "inline") return <ReadOnlyPage title="独立搜索">
          <ReadOnlyCollection items={items} onOpen={open}/>
        </ReadOnlyPage>;
        return <ReadOnlyWorkshopLibrary title="项目库" items={items} onOpen={open}
          loading={mode==="busy"} error={mode==="error"?new Error("加载失败"):null}
          actions={<button onClick={()=>setMode("inline")}>切换</button>}
          utilities={<select aria-label="反馈" value={mode} onChange={e=>setMode(e.target.value)}>
            <option value="ready">成功</option><option value="busy">等待</option>
            <option value="error">失败</option>
          </select>}/>;
      }
      createRoot(document.getElementById("root")!).render(<App/>);
    `,
    );
    execFileSync(
      process.execPath,
      [
        resolve(web, "node_modules/typescript/bin/tsc"),
        "--strict",
        "--noEmit",
        "--module",
        "esnext",
        "--moduleResolution",
        "bundler",
        "--target",
        "es2022",
        "--jsx",
        "react-jsx",
        "--types",
        "react,react-dom",
        "app.tsx",
      ],
      { cwd, stdio: "inherit" },
    );
    const output = await build({
      absWorkingDir: cwd,
      entryPoints: ["app.tsx"],
      jsx: "automatic",
      bundle: true,
      write: false,
      metafile: true,
      outfile: "app.js",
    });
    const inputs = Object.keys(output.metafile.inputs);
    expect(
      inputs
        .filter((name) => name.endsWith(".css"))
        .map((name) => name.split("/").pop())
        .sort(),
    ).toEqual(["read-only-page.css", "workshop-app-chrome.css"]);
    expect(
      inputs.filter(
        (name) => name.includes("@tanstack/") || name.includes("@fpl/theme"),
      ),
    ).toEqual([]);
    script = output.outputFiles.find((file) => file.path.endsWith(".js"))!.text;
    css = output.outputFiles.find((file) => file.path.endsWith(".css"))!.text;
  } finally {
    await rm(cwd, { recursive: true, force: true });
  }
});

for (const width of [1280, 360]) {
  test(`packed workshop controls preserve host actions and search at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 720 });
    await page.setContent(
      `<style>*{box-sizing:border-box} body{--page-gutter:12px; margin:0;padding:12px;--bg:#fff;--text:#222;--text-strong:#222;--surface:white;--muted:#555;--border:#888;--accent:blue} body[data-theme=dark]{--text-strong:white;--text:white;--surface:#222;--bg:#222;background:#222;color:white}</style><div id="root"></div>`,
    );
    await page.addStyleTag({ content: css });
    await page.addScriptTag({ content: script });
    const button = (name: string | RegExp) =>
      page.getByRole("button", { name });
    await expect(page.locator("header")).toHaveCSS(
      "flex-direction",
      width < 900 ? "column" : "row",
    );
    await button("深色").click();
    await expect(page.getByRole("heading")).toHaveCSS(
      "color",
      "rgb(255, 255, 255)",
    );
    await button("打开列表").click();
    const toolbar = page.getByRole("region", { name: "工坊公共工具栏" });
    await expect(toolbar).toBeVisible();
    await expect(toolbar.getByText("只读")).toBeVisible();
    await expect(button("深色")).toHaveCount(0);
    const search = page.getByRole("textbox", { name: "搜索内容" });
    await search.fill("ALP");
    await expect(button(/Beta/)).toHaveCount(0);
    const state = page.getByLabel("反馈");
    await state.selectOption("busy");
    await expect(page.getByRole("status")).toHaveAttribute(
      "data-variant",
      "region",
    );
    await expect(button(/Alpha/)).toHaveCount(0);
    await state.selectOption("error");
    await expect(page.getByRole("alert")).toHaveText("加载失败");
    await state.selectOption("ready");
    await expect(search).toHaveValue("ALP");
    await expect(button(/Alpha/)).toBeVisible();
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(width);
    await button(/Alpha/).click();
    await expect(page.getByRole("heading", { name: "one" })).toBeVisible();
    await button("返回列表").click();
    await button("切换").click();
    await search.fill("missing");
    await expect(page.getByText("暂无匹配的内容。")).toBeVisible();
    await search.fill("bet");
    await button(/Beta/).click();
    await expect(page.getByRole("heading", { name: "two" })).toBeVisible();
  });
}
