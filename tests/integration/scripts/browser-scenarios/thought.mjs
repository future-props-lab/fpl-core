import { resolve } from "node:path";
/** A new knowledge base must survive navigation and a full browser reload. */
export async function exerciseThought({
  page,
  expect,
  steps,
  output,
  content = false,
  prefix = "Go 页面验收",
}) {
  const title = prefix + "知识库";
  await page.getByRole("button", { name: "创建知识库", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("名称或内容", { exact: true }).fill(title);
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "新建文档", exact: true }).first(),
  ).toBeVisible();
  const projectURL = page.url();
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.getByText(title, { exact: true }).first()).toBeVisible();
  if (content) {
    const [createdResponse] = await Promise.all([
      page.waitForResponse((response) =>
        response.request().method() === "POST" &&
        /^\/v1\/thought-workshop\/knowledge-bases\/[^/]+\/documents$/.test(
          new URL(response.url()).pathname,
        )),
      page.getByRole("button", { name: "新建文档", exact: true }).first().click(),
    ]);
    expect(createdResponse.ok()).toBe(true);
    const created = await createdResponse.json();
    const titleField = page.getByRole("textbox", { name: "笔记标题", exact: true });
    // The previous note stays editable until the new document has loaded.
    await expect(titleField).toHaveAttribute("data-amadeus-id", created.id);
    const noteTitle = "Go 正文持久化验收",
      body = "通过真实页面写入并保存的思绪正文。";
    await titleField.fill(noteTitle);
    await page
      .getByRole("textbox", { name: "笔记正文", exact: true })
      .fill(body);
    await page
      .getByRole("button", { name: "笔记更多操作", exact: true })
      .click();
    await page.getByRole("menuitem", { name: "保存", exact: true }).click();
    await expect(
      page.getByText("已保存", { exact: true }).first(),
    ).toBeVisible();
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("textbox", { name: "笔记标题", exact: true }),
    ).toHaveValue(noteTitle);
    await expect(
      page.getByRole("textbox", { name: "笔记正文", exact: true }),
    ).toContainText(body);
    steps.push({ action: "create-note-edit-body-reload", noteTitle, body });
  }
  await page.screenshot({
    path: resolve(output, "saved-editor.png"),
    fullPage: true,
  });
  steps.push({
    action: "create-knowledge-reload",
    projectURL,
    title,
    persistence: "native Go",
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: resolve(output, "narrow-projects.png"),
    fullPage: true,
  });
}
