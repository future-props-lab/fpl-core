import { resolve } from "node:path";
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { createHash } from "node:crypto";
import { randomUUID } from "node:crypto";
import { exerciseSkillUploads } from "./skill-uploads.mjs";

/** Persisted source Skill rows and actual owned files; no upload/execution surrogate. */
export async function exerciseSkillReads({
  page,
  expect,
  steps,
  output,
  fixture,
  expectHTTPFailure,
}) {
  await page.goto(fixture.origin + "/core/integrations", {
    waitUntil: "domcontentloaded",
  });
  await page.getByRole("tab", { name: "Skill", exact: true }).click();
  await page
    .getByRole("button", { name: "查看 Synthetic skill 详情", exact: true })
    .click();
  const details = page.getByRole("dialog", { name: "Skill 详情", exact: true });
  await expect(details.locator("pre")).toContainText(
    "# Native Skill file proof",
  );
  await details
    .getByRole("button", { name: "docs/说明.txt", exact: true })
    .click();
  await expect(details.locator("pre")).toHaveText(
    "真实 Skill 版本中的中文文本。",
  );
  await page.screenshot({
    path: resolve(output, "skill-text.png"),
    fullPage: true,
  });
  await details
    .getByRole("button", { name: "images/像素.png", exact: true })
    .click();
  const image = details.getByRole("img", {
    name: "images/像素.png",
    exact: true,
  });
  await expect(image).toBeVisible();
  await expect
    .poll(() => image.evaluate((image) => image.complete && image.naturalWidth))
    .toBe(1);
  const pixel = await image.evaluate((image) => {
    const canvas = document.createElement("canvas");
    canvas.width = 1;
    canvas.height = 1;
    const ctx = canvas.getContext("2d");
    ctx.drawImage(image, 0, 0);
    return Array.from(ctx.getImageData(0, 0, 1, 1).data);
  });
  expect(pixel).toEqual([12, 34, 56, 255]);
  await expect(details).toContainText("3 个文件");
  await page.screenshot({
    path: resolve(output, "skill-image.png"),
    fullPage: true,
  });
  await details.getByRole("button", { name: "关闭", exact: true }).click();
  await page
    .getByRole("button", { name: "查看 Synthetic skill 版本", exact: true })
    .click();
  const versions = page
    .getByRole("dialog", { name: /Synthetic skill/ })
    .filter({ has: page.locator(".skill-version-list") });
  await expect(versions).toContainText("3 个文件");
  await expect(versions).toContainText("v1");
  const download = page.waitForEvent("download");
  await versions.getByRole("button", { name: "下载 ZIP", exact: true }).click();
  const archive = await download;
  expect(archive.suggestedFilename()).toBe("Synthetic skill-v1.zip");
  const archivePath = resolve(output, "skill-export.zip");
  await archive.saveAs(archivePath);
  const { unzipSync } = createRequire(resolve("repos/fpl-core/package.json"))(
    "fflate",
  );
  const data = await readFile(archivePath);
  const members = unzipSync(data);
  expect(Object.keys(members).sort()).toEqual([
    "SKILL.md",
    "docs/说明.txt",
    "images/像素.png",
  ]);
  expect(Buffer.from(members["SKILL.md"]).toString("utf8")).toBe(
    "---\nname: Synthetic skill\ndescription: Synthetic file proof\n---\n# Native Skill file proof\n",
  );
  expect(Buffer.from(members["docs/说明.txt"]).toString("utf8")).toBe(
    "真实 Skill 版本中的中文文本。",
  );
  // Decode the exported PNG independently of the earlier preview response.
  const exportedPixel = await page.evaluate(async (base64) => {
    const image = new Image();
    image.src = "data:image/png;base64," + base64;
    await image.decode();
    const canvas = document.createElement("canvas");
    canvas.width = 1;
    canvas.height = 1;
    const context = canvas.getContext("2d");
    context.drawImage(image, 0, 0);
    return Array.from(context.getImageData(0, 0, 1, 1).data);
  }, Buffer.from(members["images/像素.png"]).toString("base64"));
  expect(exportedPixel).toEqual([12, 34, 56, 255]);
  steps.push({
    action: "download-actual-skill-archive",
    members: Object.keys(members),
    sha256: createHash("sha256").update(data).digest("hex"),
    exportedPixel,
    executed: false,
  });
  await page.screenshot({
    path: resolve(output, "skill-versions.png"),
    fullPage: true,
  });
  steps.push({
    action: "read-owned-skill-version",
    files: 3,
    utf8TextVerified: true,
    actualImagePixel: pixel,
    version: "v1",
    executed: false,
  });
  const toggle = versions.getByRole("switch", { name: "启用", exact: true });
  const initiallyEnabled =
    (await toggle.getAttribute("aria-checked")) === "true";
  const change = () =>
    page.waitForResponse(
      (r) =>
        r.request().method() === "PATCH" &&
        new URL(r.url()).pathname === "/v1/core/integrations/skills/skill",
    );
  let saving = change();
  await toggle.click();
  expect((await saving).status()).toBe(200);
  await expect(toggle).toHaveAttribute(
    "aria-checked",
    String(!initiallyEnabled),
  );
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "Skill", exact: true }).click();
  await page
    .getByRole("button", { name: "查看 Synthetic skill 版本", exact: true })
    .click();
  await expect(toggle).toHaveAttribute(
    "aria-checked",
    String(!initiallyEnabled),
  );
  saving = change();
  await toggle.click();
  expect((await saving).status()).toBe(200);
  await expect(toggle).toHaveAttribute(
    "aria-checked",
    String(initiallyEnabled),
  );
  await versions.getByRole("button", { name: "关闭", exact: true }).click();
  await page
    .getByRole("button", { name: "编辑 Synthetic skill 标签", exact: true })
    .click();
  const tags = page.getByRole("dialog", {
    name: "编辑 Synthetic skill 标签与适用工坊",
    exact: true,
  });
  const tag = "归档验收-" + randomUUID().slice(0, 8);
  await tags
    .getByPlaceholder("例如：MiniMax H3，视频生成，产品广告", { exact: true })
    .fill(tag);
  saving = change();
  await tags.getByRole("button", { name: "保存", exact: true }).click();
  expect((await saving).status()).toBe(200);
  await expect(tags).toBeHidden();
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "Skill", exact: true }).click();
  await expect(
    page.getByLabel("Synthetic skill 标签", { exact: true }),
  ).toContainText(tag);
  await page.screenshot({
    path: resolve(output, "skill-configuration.png"),
    fullPage: true,
  });
  steps.push({
    action: "save-skill-metadata",
    toggleReloadVerified: true,
    tag,
    tagReloadVerified: true,
    executed: false,
  });
  await exerciseSkillUploads({
    page,
    expect,
    steps,
    output,
    expectHTTPFailure,
  });
}
