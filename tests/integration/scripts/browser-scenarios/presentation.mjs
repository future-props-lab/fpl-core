import { resolve } from "node:path";
/** Drive the public editor; reload verifies persistence rather than optimistic UI state. */
export async function exercisePresentation({
  page,
  expect,
  steps,
  output,
  content = false,
  prefix = "Go 页面验收",
}) {
  const title = prefix + "文稿",
    renamed = title + " · 已编辑",
    notes = "真实页面保存的讲解内容";
  await page.getByRole("button", { name: "新建演示文稿", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("文稿名称", { exact: true }).fill(title);
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(
    page.getByRole("textbox", { name: "文稿名称", exact: true }),
  ).toHaveValue(title);
  await page
    .getByRole("textbox", { name: "文稿名称", exact: true })
    .fill(renamed);
  await page.getByRole("button", { name: "演示者备注", exact: false }).click();
  await page
    .getByRole("textbox", { name: "演示者备注", exact: true })
    .fill(notes);
  await page.getByRole("button", { name: "保存文稿", exact: true }).click();
  await expect(page.locator(".presentation-save-state")).toHaveText("已保存");
  const editorURL = page.url();
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(
    page.getByRole("textbox", { name: "文稿名称", exact: true }),
  ).toHaveValue(renamed);
  await page.getByRole("button", { name: "演示者备注", exact: false }).click();
  await expect(
    page.getByRole("textbox", { name: "演示者备注", exact: true }),
  ).toHaveValue(notes);
  if (content) {
    await page
      .getByRole("button", { name: "在当前页后新建幻灯片", exact: true })
      .click();
    await page.getByRole("button", { name: "保存文稿", exact: true }).click();
    await expect(page.locator(".presentation-save-state")).toHaveText("已保存");
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("button", { name: "幻灯片 2", exact: true }),
    ).toBeVisible();
    steps.push({ action: "add-slide-save-reload", persistedSlides: 2 });
  }
  await page.screenshot({
    path: resolve(output, "saved-editor.png"),
    fullPage: true,
  });
  steps.push({
    action: "create-edit-save-reload",
    editorURL,
    title: renamed,
    notes,
    persistence: "native Go",
  });
  await page.getByRole("button", { name: "返回文稿列表", exact: true }).click();
  await expect(page.getByText(renamed, { exact: true })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: resolve(output, "narrow-projects.png"),
    fullPage: true,
  });
}
