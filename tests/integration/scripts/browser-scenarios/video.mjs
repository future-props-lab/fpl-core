import { resolve } from "node:path";
export async function exerciseVideo({
  page,
  expect,
  steps,
  output,
  content = false,
  prefix = "Go 页面验收",
}) {
  await page
    .getByRole("button", { name: "新建剪辑", exact: true })
    .first()
    .click();
  const title = prefix + "剪辑";
  const input = page.getByRole("textbox", { name: "项目名称", exact: true });
  await input.fill(title);
  const saved = page.waitForResponse(
    (r) =>
      r.request().method() === "PATCH" &&
      new URL(r.url()).pathname.startsWith("/v1/video-editor/projects/") &&
      r.status() === 200,
  );
  await input.press("Enter");
  await saved;
  const projectURL = page.url();
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(
    page.getByRole("textbox", { name: "项目名称", exact: true }),
  ).toHaveValue(title);
  await expect(page.locator(".ve-save-state")).toContainText("已自动保存");
  if (content) {
    const saved = page.waitForResponse(
      (r) =>
        r.request().method() === "POST" &&
        new URL(r.url()).pathname.endsWith("/timeline/operations"),
    );
    await page.getByRole("button", { name: "纯色黑幕", exact: true }).click();
    expect((await saved).status()).toBe(200);
    await expect(page.locator("[data-clip-id]")).toHaveCount(1);
    const color = "#123456";
    await page.locator("[data-clip-id]").click();
    const [colorSaved] = await Promise.all([
      page.waitForResponse(
        (r) =>
          r.request().method() === "POST" &&
          new URL(r.url()).pathname.endsWith("/timeline/operations"),
      ),
      (async () => {
        await page.getByLabel("颜色", { exact: true }).fill(color);
        await page.getByLabel("颜色", { exact: true }).press("Tab");
      })(),
    ]);
    expect(colorSaved.status()).toBe(200);
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(page.locator("[data-clip-id]")).toHaveCount(1);
    await page.locator("[data-clip-id]").click();
    await expect(page.getByLabel("颜色", { exact: true })).toHaveValue(color);
    const precise = page.getByRole("button", { name: "精确停帧", exact: true });
    if (!(await precise.getAttribute("class"))?.split(" ").includes("active"))
      await precise.click();
    const image = page.getByAltText("后端精确停帧", { exact: true });
    await expect(image).toBeVisible({ timeout: 20000 });
    await expect
      .poll(() => image.evaluate((img) => img.complete && img.naturalWidth > 0))
      .toBe(true);
    const pixel = await image.evaluate((img) => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = 1;
      const ctx = canvas.getContext("2d");
      ctx.drawImage(
        img,
        -Math.floor(img.naturalWidth / 2),
        -Math.floor(img.naturalHeight / 2),
      );
      return Array.from(ctx.getImageData(0, 0, 1, 1).data);
    });
    expect(pixel).toEqual([18, 52, 86, 255]);
    steps.push({
      action: "create-edit-color-clip-reload-exact-frame",
      persistedClips: 1,
      color,
      centerPixel: pixel,
    });
  }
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
  await page.getByRole("button", { name: "返回剪辑列表", exact: true }).click();
  await expect(page.getByText(title, { exact: true })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: resolve(output, "narrow-projects.png"),
    fullPage: true,
  });
}
