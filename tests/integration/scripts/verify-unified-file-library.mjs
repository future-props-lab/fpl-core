/** Real browser and HTTP acceptance against isolated product state. No live accounts. */
import { createRequire } from "node:module";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { mkdir, mkdtemp, readFile, writeFile, open } from "node:fs/promises";
import { spawn, execFileSync } from "node:child_process";
import { createServer } from "node:net";
import assert from "node:assert/strict";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const output = resolve(root, ".local/file-library");
await mkdir(resolve(output, "fixtures"), { recursive: true });
execFileSync(resolve(root, "repos/visual-workshop/.runtime/venv/bin/python"), [
  "-c",
  `from pathlib import Path
from PIL import Image
import wave
p=Path(${JSON.stringify(resolve(output, "fixtures"))})
Image.new('RGB',(32,24),'#20a0b0').save(p/'library-image.png')
with wave.open(str(p/'library-audio.wav'),'wb') as w:
 w.setnchannels(1);w.setsampwidth(2);w.setframerate(16000);w.writeframes(b'\\0\\0'*32000)
`,
]);
const png = await readFile(resolve(output, "fixtures/library-image.png"));
const wav = await readFile(resolve(output, "fixtures/library-audio.wav"));
const { chromium, expect } = createRequire(
  resolve(root, "repos/visual-workshop/web/package.json"),
)("@playwright/test");
const products = process.argv.slice(2).length
  ? process.argv.slice(2)
  : [
      "visual-workshop",
      "presentation-workshop",
      "video-editor",
      "thought-workshop",
      "galgame-workshop",
      "audio-annotation",
    ];
const modules = {
  "visual-workshop": "fpl_visual",
  "presentation-workshop": "fpl_presentation",
  "video-editor": "fpl_video",
  "thought-workshop": "fpl_thought",
  "galgame-workshop": "fpl_galgame",
  "audio-annotation": "fpl_annotation",
};
let results = [];
try {
  results = JSON.parse(await readFile(resolve(output, "browser-results.json"), "utf8")).filter(result => !products.includes(result.product));
} catch {}

for (const product of products) {
  const evidence = await mkdtemp(resolve(output, product + "-"));
  const socket = createServer();
  await new Promise((r) => socket.listen(0, "127.0.0.1", r));
  const port = socket.address().port;
  await new Promise((r) => socket.close(r));
  const origin = `http://127.0.0.1:${port}`,
    secret = "unified-library-isolated-launch-secret";
  const log = await open(resolve(evidence, "backend.log"), "a");
  const service = spawn(
    resolve(root, "repos", product, ".runtime/venv/bin/python"),
    [
      "-c",
      `from pathlib import Path
import uvicorn
from ${modules[product]}.embedded import prepare
from ${modules[product]}.gateway import create_app
root=Path(${JSON.stringify(resolve(evidence, "state"))})
host=prepare(root,${port})
app=create_app(root,port=${port},run_worker=False,embedded_core=host,launch_secret=${JSON.stringify(secret)})
uvicorn.run(app,host='127.0.0.1',port=${port},log_level='error')
`,
    ],
    {
      cwd: resolve(root, "repos", product),
      env: {
        ...process.env,
        PYTHONPATH:
          resolve(root, "repos", product, "python") +
          ":" +
          resolve(root, "repos/fpl-core/python"),
      },
      stdio: ["ignore", log.fd, log.fd],
    },
  );
  await log.close();
  let browser, page;
  try {
    browser = await chromium.launch({ channel: "chrome", headless: true });
    const context = await browser.newContext({
      viewport: { width: 1440, height: 960 },
      reducedMotion: "reduce",
    });
    for (let i = 0; i < 150; i++) {
      if (service.exitCode !== null) throw Error("Backend exited");
      try {
        if ((await context.request.get(origin + "/ready")).ok()) break;
      } catch {}
      await new Promise((r) => setTimeout(r, 200));
    }
    await expect(
      await context.request.post(origin + "/__desktop/session", {
        headers: { Origin: origin, "x-fpl-launch": secret },
      }),
    ).toBeOK();
    const csrf = (await context.cookies()).find((c) =>
      c.name.endsWith("_csrf"),
    ).value;
    const headers = { Origin: origin, "X-CSRF-Token": csrf };
    async function post(path, data) {
      const response = await context.request.post(origin + path, {
        headers,
        data,
      });
      if (!response.ok()) throw Error(path + ": " + (await response.text()));
      return response.json();
    }
    async function get(path) {
      const response = await context.request.get(origin + path);
      if (!response.ok()) throw Error(path + ": " + (await response.text()));
      return response.json();
    }
    async function resource(name, type, buffer) {
      const data = await post("/v1/core/rpc", {
        method: "resource.put",
        params: {
          name,
          mime_type: type,
          data_base64: buffer.toString("base64"),
        },
      });
      return data.result || data;
    }
    const image = await resource("library-image.png", "image/png", png),
      audio = await resource("library-audio.wav", "audio/wav", wav),
      text = await resource(
        "library-note.txt",
        "text/plain",
        Buffer.from("preserved original"),
      );
    let project, note;
    if (product === "thought-workshop") {
      project = await post("/v1/thought-workshop/knowledge-bases", {
        title: "文件库验收",
        description: "",
      });
      note = await post("/v1/thought-workshop/notes", {
        knowledge_base_id: project.id,
        expected_knowledge_revision: project.revision,
        title: "附件验收",
        schema_version: 2,
        favorite: false,
        pinned: false,
        document: { type: "doc", content: [{ type: "paragraph" }] },
      });
    } else if (product === "audio-annotation") {
      const response = await context.request.post(origin + "/v1/files", {
        headers,
        multipart: {
          upload: { name: "source.wav", mimeType: "audio/wav", buffer: wav },
        },
      });
      await expect(response).toBeOK();
      project = await post("/v1/audio-annotation/projects", {
        title: "文件库验收",
        asset_id: (await response.json()).id,
      });
    } else {
      const body = { title: "文件库验收" };
      if (product === "visual-workshop") body.kind = "canvas";
      if (product === "presentation-workshop")
        body.document = {
          version: 3,
          width: 1280,
          height: 720,
          slides: [
            { id: "slide1", background: "#ffffff", notes: "", elements: [] },
          ],
        };
      project = await post(`/v1/${product}/projects`, body);
    }
    const attach = (id) =>
      post("/v1/app/project-files", {
        project_id: project.id,
        source: "core",
        source_id: id,
      });
    await attach(image.id);
    await attach(audio.id);
    await attach(text.id);
    const before = (await get("/v1/app/project-files?project_id=" + project.id))
      .items;
    page = await context.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.goto(origin + "/core/project-files?project=" + project.id);
    await expect(page).toHaveURL(origin + "/core/files?project=" + project.id);
    await expect(
      page.getByRole("heading", { name: "文件库", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("library-note.txt", { exact: true }),
    ).toBeVisible();
    await page.getByRole("button", {name:"预览 library-note.txt",exact:true}).click();
    const preview=page.getByRole("dialog",{name:"library-note.txt",exact:true});
    await expect(preview.getByText("preserved original",{exact:true})).toBeVisible();
    await preview.getByRole("button",{name:"关闭",exact:true}).click();
    await page
      .getByLabel("上传项目附件", { exact: true })
      .setInputFiles({
        name: "new-attachment.txt",
        mimeType: "text/plain",
        buffer: Buffer.from("new attachment"),
      });
    await expect(
      page.getByText("new-attachment.txt", { exact: true }),
    ).toBeVisible();
    await page.screenshot({ path: resolve(evidence, "library-light.png") });
    const dark = page.getByRole("button", { name: "深色", exact: true });
    if (await dark.count()) await dark.click();
    await page.setViewportSize({ width: 390, height: 844 });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await writeFile(resolve(evidence, "layout.json"), JSON.stringify(await page.evaluate(() => ({
      shells: [...document.querySelectorAll(".studio-shell")].map(el => ({bounds: el.getBoundingClientRect().toJSON(),text:el.innerText.slice(0,80)})),
      roots: document.querySelectorAll("#root").length,
      body: {height:document.body.scrollHeight,width:document.body.scrollWidth},
    })), null, 2));
    await page.screenshot({
      path: resolve(evidence, "library-dark-narrow.png"),
    });
    assert(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth + 1,
      ),
      "horizontal overflow",
    );
    await page.setViewportSize({ width: 1440, height: 960 });
    const newRow = page
      .locator(".file-asset-item")
      .filter({ has: page.getByText("new-attachment.txt", { exact: true }) });
    await newRow
      .getByRole("button", { name: "移除项目关联", exact: true })
      .click();
    await expect(
      page.getByText("new-attachment.txt", { exact: true }),
    ).toHaveCount(0);
    const after = (await get("/v1/app/project-files?project_id=" + project.id))
      .items;
    assert.equal(after.length, before.length);
    for (const receipt of before) {
      const response = await context.request.get(origin + receipt.content_url);
      assert(response.ok());
      if (receipt.source_id === image.id)
        assert.deepEqual(await response.body(), png);
    }
    await page.goto(origin + "/core/files");
    await expect(
      page.getByText("new-attachment.txt", { exact: true }),
    ).toBeVisible();
    await page.goto(origin + "/core/legacy-files");
    await expect(
      page.getByRole("heading", { name: "旧文件整理" }),
    ).toBeVisible();
    await page.getByLabel("目标项目", { exact: true }).selectOption(project.id);
    await page
      .getByRole("checkbox", { name: "选择 new-attachment.txt", exact: true })
      .check();
    await page.getByRole("button", { name: "归档到项目", exact: true }).click();
    await page.getByRole("link", { name: "在文件库查看项目附件" }).click();
    await expect(
      page.getByText("new-attachment.txt", { exact: true }),
    ).toBeVisible();
    // Enter the real native editor/selector and import an attachment through its normal upload path.
    let editorPath = `/apps/${product}/projects/${project.id}`;
    if (["video-editor", "galgame-workshop"].includes(product))
      editorPath += "/editor";
    if (product === "visual-workshop") editorPath += "/canvas";
    if (product === "thought-workshop")
      editorPath = `/apps/thought-workshop/knowledge-bases/${project.id}/documents/${note.id}`;
    if (product === "audio-annotation") editorPath = "/apps/audio-annotation";
    await page.goto(origin + editorPath);
    await expect(
      page.getByRole("link", { name: "项目文件", exact: true }),
    ).toHaveCount(0);
    if (product === "visual-workshop")
      await page
        .getByRole("button", { name: "导入 / 管理素材", exact: true })
        .click();
    if (product === "presentation-workshop")
      await page.getByRole("button", { name: "文件库", exact: true }).click();
    if (product === "audio-annotation")
      await page.getByRole("button", { name: "新建任务", exact: true }).click();
    if (product === "galgame-workshop") {
      await page.getByRole("button", { name: "资产", exact: true }).click();
      await page.screenshot({ path: resolve(evidence, "native-before.png") });
      await page
        .getByRole("button", { name: "场景", exact: true })
        .first()
        .click();
      await page
        .getByRole("button", { name: /添加场景|新建场景/ })
        .first()
        .click();
      await page
        .getByRole("button", { name: /添加.*图层|添加图片/ })
        .first()
        .click();
    }
    await page
      .getByRole("button", { name: "从文件库附件选择", exact: true })
      .first()
      .click();
    const picker = page.getByRole("dialog", {
      name: "选择文件库附件",
      exact: true,
    });
    await expect(picker).toBeVisible();
    await picker.getByRole("button", {name:"关闭",exact:true}).click();
    await expect(picker).toHaveCount(0);
    await page.getByRole("button", {name:"从文件库附件选择",exact:true}).first().click();
    await expect(picker).toBeVisible();
    await picker
      .getByLabel("搜索文件库附件")
      .fill(
        product === "audio-annotation"
          ? "library-audio.wav"
          : product === "thought-workshop"
            ? "library-note.txt"
            : "library-image.png",
      );
    await picker
      .getByRole("button", {
        name:
          product === "audio-annotation"
            ? /library-audio.wav/
            : product === "thought-workshop"
              ? /library-note.txt/
              : /library-image.png/,
      })
      .click();
    await expect(picker).toHaveCount(0, { timeout: 30000 });
    if (product === "thought-workshop")
      await expect(page.locator(".thought-attachment")).toBeVisible();
    if (product === "presentation-workshop") {
      await expect
        .poll(
          async () =>
            (await get(`/v1/presentation-workshop/projects/${project.id}`))
              .document.slides[0].elements.length,
          { timeout: 15000 },
        )
        .toBeGreaterThan(0);
      await page.getByRole("button", {name:"从头放映",exact:true}).click();
      const show=page.getByRole("dialog",{name:"幻灯片放映",exact:true});
      await expect(show).toBeVisible();
      await expect.poll(() => show.locator("img").evaluateAll(images => images.some(image => image.complete && image.naturalWidth > 0))).toBe(true);
      await page.screenshot({path:resolve(evidence,"slideshow.png")});
      await show.getByRole("button",{name:"退出放映",exact:true}).click();
      const saved = await get(
        `/v1/presentation-workshop/projects/${project.id}`,
      );
      const response = await context.request.post(
        origin + `/v1/presentation-workshop/projects/${project.id}/export`,
        { headers, data: { expected_revision: saved.revision } },
      );
      await expect(response).toBeOK();
      await writeFile(
        resolve(evidence, "imported.pptx"),
        await response.body(),
      );
    }
    await page.screenshot({ path: resolve(evidence, "native-imported.png") });
    assert.equal(errors.length, 0, errors.join("\n"));
    results.push({ product, passed: true, evidence });
    console.log(product + ": PASS");
  } catch (error) {
    if (page) {
      await page
        .screenshot({ path: resolve(evidence, "failure.png") })
        .catch(() => {});
      await writeFile(
        resolve(evidence, "failure.txt"),
        await page
          .locator("body")
          .innerText()
          .catch(() => ""),
      );
    }
    results.push({ product, passed: false, evidence, error: String(error) });
    console.error(product + ": " + error);
  } finally {
    if (browser) await browser.close();
    service.kill("SIGTERM");
  }
  await writeFile(
    resolve(output, "browser-results.json"),
    JSON.stringify(results, null, 2),
  );
}
if (results.some((r) => !r.passed)) process.exitCode = 1;
