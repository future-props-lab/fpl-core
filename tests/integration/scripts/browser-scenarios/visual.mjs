import { resolve } from "node:path";
export async function exerciseVisual({
  page,
  expect,
  steps,
  output,
  content = false,
  prefix = "Go 页面验收",
}) {
  await page.getByRole("button", { name: "新建项目", exact: true }).click();
  const title = prefix + "画布";
  await page.locator(".project-header-title").click();
  const input = page.getByRole("textbox", { name: "项目名称", exact: true });
  await input.fill(title);
  const saved = page.waitForResponse(
    (r) =>
      r.request().method() === "PATCH" &&
      new URL(r.url()).pathname.startsWith("/v1/visual-workshop/projects/") &&
      r.status() === 200,
  );
  await input.press("Enter");
  await saved;
  await expect(page.locator(".project-header-title")).toHaveText(title);
  if (content) {
    await page
      .locator(".visual-canvas-surface")
      .click({ button: "right", position: { x: 280, y: 230 } });
    const saved = page.waitForResponse(
      (r) =>
        r.request().method() === "PUT" &&
        new URL(r.url()).pathname.endsWith("/canvas"),
    );
    await page
      .getByRole("menuitem", { name: "添加文本节点", exact: true })
      .click();
    expect((await saved).status()).toBe(200);
    await expect(page.locator(".canvas-node.text")).toHaveCount(1);
    const text = "原生 Go 画布保存的正文";
    const textarea = page.locator(".canvas-node.text textarea");
    const textSaved = page.waitForResponse(
      (r) =>
        r.request().method() === "PUT" &&
        new URL(r.url()).pathname.endsWith("/canvas"),
    );
    await textarea.fill(text);
    await textarea.press("Tab");
    expect((await textSaved).status()).toBe(200);
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(page.locator(".canvas-node.text")).toHaveCount(1);
    await expect(page.locator(".canvas-node.text textarea")).toHaveValue(text);
    steps.push({
      action: "create-edit-text-node-reload",
      persistedNodes: 1,
      text,
    });
  }
  const projectURL = page.url();
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator(".project-header-title")).toHaveText(title);
  await expect.poll(() => page.locator(".project-header-brand").evaluate(
    (image) => image.complete && image.naturalWidth > 0,
  )).toBe(true);
  await page.screenshot({
    path: resolve(output, "saved-editor.png"),
    fullPage: true,
  });
  steps.push({
    action: "create-rename-reload",
    projectURL,
    title,
    persistence: "native Go",
  });
  await page.getByRole("button", { name: "返回项目列表", exact: true }).click();
  await expect(
    page.getByRole("button", { name: `打开 ${title}`, exact: true }),
  ).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: resolve(output, "narrow-projects.png"),
    fullPage: true,
  });
}
