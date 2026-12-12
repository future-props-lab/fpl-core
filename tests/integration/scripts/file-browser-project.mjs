import assert from "node:assert/strict";
import { resolve } from "node:path";

export async function exerciseProject(
  { page, context, origin, product, evidence, expect, browserRoot, record },
  seed,
) {
  const { get, png, scenes, wav, text, image, audio, note, nativeFiles } = seed;
  let { project } = seed;
  const visual = product === "visual-workshop";
  const thought = product === "thought-workshop";
  const presentation = product === "presentation-workshop";
  const annotation = product === "audio-annotation";
  const galgame = product === "galgame-workshop";
  const projectPath = "/v1/" + product + "/projects/";
  let editorPath = `/apps/${product}/projects/${project.id}`;
  if (["video-editor", "galgame-workshop"].includes(product))
    editorPath += "/editor";
  if (visual) editorPath += "/canvas";
  if (thought)
    editorPath = `/apps/thought-workshop/knowledge-bases/${project.id}/documents/${note.id}`;
  if (annotation) editorPath = "/apps/audio-annotation";
  await page.goto(origin + editorPath);
  if (visual) {
    await page.getByRole("button", { name: "上传素材", exact: true }).click();

    await page.getByRole("tab", { name: "总文件" }).click();
    const choice = page.getByRole("option", { name: /scene-02/ });
    await expect(choice).toBeVisible();
    await expect
      .poll(() =>
        choice
          .locator("img")
          .evaluateAll((nodes) => nodes.some((img) => img.naturalWidth > 0)),
      )
      .toBe(true);
    await choice.click();
    await page.screenshot({ path: resolve(evidence, "native-picker.png") });
    await page.getByRole("button", { name: "添加到看板", exact: true }).click();
  } else {
    if (product === "video-editor") {
      await page
        .getByRole("button", { name: "向未分类添加素材", exact: true })
        .click();
      await page
        .getByRole("menuitem", { name: "从其他项目导入", exact: true })
        .click();
    }
    if (presentation)
      await page.getByRole("button", { name: "文件库", exact: true }).click();
    if (thought)
      await page
        .getByRole("button", { name: "选择素材", exact: true })
        .first()
        .click();
    if (annotation)
      await page.getByRole("button", { name: "新建任务", exact: true }).click();
    if (galgame) {
      await page.getByRole("button", { name: "资产", exact: true }).click();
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
    const picker = page.locator(".shared-file-browser.browser-picker").last();
    await expect(picker).toBeVisible();
    await picker.getByRole("tab", { name: "文件库", exact: true }).click();
    await picker
      .getByLabel("搜索文件或文件夹", { exact: true })
      .fill(
        product === "audio-annotation"
          ? "library-audio.wav"
          : product === "thought-workshop"
            ? "library-note.txt"
            : "library-image.png",
      );
    await expect(picker.locator(".file-asset-item")).toHaveCount(1);
    if (!["audio-annotation", "thought-workshop"].includes(product))
      await expect
        .poll(
          () =>
            picker
              .locator(".file-item-preview img")
              .evaluateAll((images) =>
                images.some(
                  (image) => image.complete && image.naturalWidth > 0,
                ),
              ),
          { timeout: 15000 },
        )
        .toBe(true);
    await page.screenshot({ path: resolve(evidence, "native-picker.png") });
    await picker.locator(".file-asset-item .file-item-main").click();
    await picker
      .getByRole("button", { name: "使用所选素材", exact: true })
      .click();
  }
  if (thought) await expect(page.locator(".thought-attachment")).toBeVisible();

  const assetsPath = visual
    ? "/v1/files?project_id=" + project.id + "&include_svg=true"
    : projectPath + project.id + "/assets";
  if (visual || galgame || product === "video-editor")
    await expect.poll(async () => (await get(assetsPath)).items.length).toBe(1);
  if (presentation)
    await expect
      .poll(
        async () =>
          (await get(`/v1/presentation-workshop/projects/${project.id}`))
            .document.slides[0].elements.length,
        { timeout: 15000 },
      )
      .toBeGreaterThan(0);
  if (annotation) {
    const create = page
      .getByRole("dialog", { name: "新建标注任务", exact: true })
      .getByRole("button", { name: "创建并打开", exact: true });
    await expect(create).toBeEnabled();
    await create.click();
    await expect
      .poll(
        async () => (await get("/v1/audio-annotation/projects")).items.length,
      )
      .toBe(2);
  }
  if (thought)
    await expect
      .poll(
        async () =>
          JSON.stringify(
            (await get(`/v1/thought-workshop/notes/${note.id}`)).document,
          ),
        { timeout: 15000 },
      )
      .toContain('"attachment"');
  record("在工坊真实编辑入口选用文件库素材，核验业务接口或文档结果");
  await page.screenshot({ path: resolve(evidence, "native-result.png") });
  await page.reload();
  if (thought)
    await expect(page.locator(".thought-attachment")).toBeVisible({
      timeout: 15000,
    });

  if (annotation) {
    const created = (await get("/v1/audio-annotation/projects")).items.find(
      (x) => x.id !== project.id,
    );
    assert(created && created.title === "library-audio");
    project = await get(projectPath + created.id);
  }
  const projectScope = origin + "/core/files?project=" + project.id;
  const linked = browserRoot.locator(
    '[data-file-key^="project:' + project.id + ':"].file-asset-item',
  );
  const openFiles = async (count) => {
    if (!thought && !presentation) return page.goto(projectScope);
    const projectUrl = origin + "/v1/app/file-projects/" + project.id;
    // Detect full reads even when their responses are still in flight.
    let requestedDocument = false;
    const observe = (request) => {
      if (request.method() !== "GET") return;
      const path = new URL(request.url()).pathname;
      if (
        path === projectPath + project.id ||
        path === "/v1/thought-workshop/knowledge-bases/" + project.id ||
        /^\/v1\/thought-workshop\/notes(?:\/|$)/.test(path)
      )
        requestedDocument = true;
    };
    page.on("request", observe);
    try {
      const [response] = await Promise.all([
        page.waitForResponse((res) => res.url() === projectUrl + "/references"),
        page.goto(projectScope),
      ]);
      assert.equal(response.status(), 200);
      const payload = await response.json();
      assert.deepEqual(Object.keys(payload), ["asset_ids"]);
      assert(Array.isArray(payload.asset_ids));
      assert.equal(payload.asset_ids.length, count);
      await expect(
        count ? linked : browserRoot.locator(".file-empty"),
      ).toBeVisible();
      assert(!requestedDocument);
    } finally {
      page.off("request", observe);
    }
    record(`文件页从工坊读取 ${count} 个当前素材编号，无需下载文稿或笔记全文`);
  };
  await openFiles(1);
  await expect(page).toHaveURL(projectScope);
  if (galgame) {
    const [asset] = (await get(assetsPath)).items;
    for (const folder of asset.virtualPath
      .split("/")
      .filter(Boolean)
      .slice(0, -1))
      await browserRoot
        .getByRole("button", { name: "打开文件夹 " + folder, exact: true })
        .click();
  }
  await expect(linked).toHaveCount(1);
  await expect(linked).toBeVisible();
  await page.screenshot({ path: resolve(evidence, "project-files.png") });
  record("重载后在项目文件中核对编辑器选用的附件");

  // Use each workshop's actual owner of the reference.
  if (thought || presentation) {
    await page.goto(origin + editorPath);
    const item = page.locator(
      thought
        ? ".thought-attachment"
        : ".presentation-canvas [data-element-id]",
    );
    await item.click();
    if (thought) {
      // A highlighted card alone does not guarantee a real editor selection.
      await expect(item).toHaveClass(/is-selected/);
      await expect(
        page.locator(".thought-rich-editor .ProseMirror"),
      ).toBeFocused();
      await expect
        .poll(() =>
          item.evaluate((node) => {
            const selection = node.ownerDocument.getSelection();
            return (
              !!selection &&
              !selection.isCollapsed &&
              selection.getRangeAt(0).intersectsNode(node)
            );
          }),
        )
        .toBe(true);
    }
    await page.keyboard.press("Backspace");
    await expect(item).toHaveCount(0);
    if (thought) {
      await expect
        .poll(
          async () =>
            JSON.stringify(
              (await get("/v1/thought-workshop/notes/" + note.id)).document,
            ),
          { timeout: 15000 },
        )
        .not.toContain('"attachment"');
    } else {
      await expect
        .poll(
          async () =>
            (await get(projectPath + project.id)).document.slides[0].elements
              .length,
          { timeout: 15000 },
        )
        .toBe(0);
    }
  } else if (annotation) {
    await page.goto(origin + editorPath);
    await page
      .getByRole("button", { name: "删除" + project.title, exact: true })
      .click();
    const confirmation = page.getByRole("alertdialog", {
      name: "删除标注任务？",
    });
    await expect(confirmation).toContainText("原始录音会继续保留在文件库中");
    await confirmation.getByRole("button", { name: "删除任务" }).click();
    await expect
      .poll(async () =>
        (await get("/v1/audio-annotation/projects")).items.map((p) => p.id),
      )
      .not.toContain(project.id);
    const stillThere = await context.request.get(
      origin + "/v1/files/" + project.asset_id + "/content",
    );
    assert.equal(stillThere.status(), 200);
    assert((await stillThere.body()).equals(wav));
  } else if (visual) {
    await page.goto(
      origin + "/apps/visual-workshop/projects/" + project.id + "/assets",
    );
    await page.getByRole("button", { name: /更多操作 scene-02/ }).click();
    await page.getByRole("menuitem", { name: "移除引用" }).click();
    await expect(
      page.getByText(
        "只会从当前项目移除引用，文件管理中的源文件不会受到影响。",
      ),
    ).toBeVisible();
    await page.getByRole("button", { name: "移除引用", exact: true }).click();
    await expect.poll(async () => (await get(assetsPath)).items.length).toBe(0);
  } else {
    await linked.locator("summary").click();
    await linked.getByRole("menuitem", { name: "移除文件" }).click();
    const confirmation = page.getByRole("dialog", { name: "移除文件" });
    await confirmation.getByRole("button", { name: "确认" }).click();
    await expect(confirmation).toHaveCount(0);
    await expect.poll(async () => (await get(assetsPath)).items.length).toBe(0);
  }
  if (!annotation) {
    await openFiles(0);
    await expect(
      browserRoot.getByText("文件库验收", { exact: true }).first(),
    ).toBeVisible();
    await expect(browserRoot.locator(".file-asset-item")).toHaveCount(0);
  }
  const source = annotation ? audio : thought ? text : image;
  const sourcePath = visual
    ? "/v1/files/" + nativeFiles[1].id + "/content"
    : "/v1/core/file-library/entries/" + source.id + "/content";
  const content = await context.request.get(origin + sourcePath);
  assert.equal(content.status(), 200);
  assert(
    (await content.body()).equals(
      visual
        ? scenes[1]
        : annotation
          ? wav
          : thought
            ? Buffer.from("preserved original")
            : png,
    ),
  );
  record(
    annotation
      ? "删除临时标注任务后录音和原件逐字节一致"
      : "解除引用后原件逐字节一致",
  );

  return sourcePath;
}
