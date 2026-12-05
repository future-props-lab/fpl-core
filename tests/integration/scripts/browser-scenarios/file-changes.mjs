import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve } from "node:path";
/** The four providers consume the same file UI/SDK, through real Go requests. */
export async function exerciseFileChanges({
  page,
  expect,
  steps,
  output,
  fileName,
  baseFolderName,
}) {
  const folderName = "验收目录-" + fileName;
  const renamed = fileName.replace(/\.txt$/, "-renamed.txt");
  const cards = (name) =>
    page
      .locator(".file-asset-item,.file-folder-item")
      .filter({ hasText: name });
  async function menu(name, action) {
    await page
      .locator(
        "summary[aria-label=" + JSON.stringify(name + " 的更多操作") + "]",
      )
      .click();
    await page.getByRole("menuitem", { name: action, exact: true }).click();
  }
  async function confirm(dialog, method, part) {
    const [response] = await Promise.all([
      page.waitForResponse(
        (r) =>
          r.request().method() === method &&
          new URL(r.url()).pathname.includes("/v1/core/file-library/" + part),
      ),
      dialog.getByRole("button", { name: "确认", exact: true }).click(),
    ]);
    expect(response.status()).toBe(200);
    await expect(dialog).toBeHidden();
  }
  // The aggregate root keeps the original application upload destination.
  // Enter a real Core folder before creating a Core-owned child directory.
  await page
    .getByRole("button", { name: "打开文件夹 " + baseFolderName, exact: true })
    .click();
  await page.getByRole("button", { name: "新建文件夹", exact: true }).click();
  let dialog = page.getByRole("dialog", { name: "新建文件夹", exact: true });
  await dialog
    .getByRole("textbox", { name: "名称", exact: true })
    .fill(folderName);
  await confirm(dialog, "POST", "folders");
  await expect(cards(folderName)).toHaveCount(1);
  await page.getByRole("button", { name: "文件管理", exact: true }).click();
  await menu(fileName, "重命名");
  dialog = page.getByRole("dialog", { name: "重命名", exact: true });
  await dialog
    .getByRole("textbox", { name: "名称", exact: true })
    .fill(renamed);
  await confirm(dialog, "PATCH", "entries/");
  await expect(cards(renamed)).toHaveCount(1);
  await page
    .getByRole("button", { name: "预览 " + renamed, exact: true })
    .click();
  const preview = page.getByRole("dialog", { name: renamed, exact: true });
  await expect(preview.locator("pre")).toHaveText(
    "Native Go public file proof.",
  );
  await preview
    .getByRole("button", { name: "关闭" + renamed, exact: true })
    .click();
  await menu(renamed, "移动到…");
  dialog = page.getByRole("dialog", { name: "移动到文件夹", exact: true });
  await dialog.getByRole("button", { name: "目标文件夹", exact: true }).click();
  const picker = page.getByRole("dialog", {
    name: "选择目标文件夹",
    exact: true,
  });
  await picker.getByRole("radio", { name: folderName, exact: true }).check();
  await picker.getByRole("button", { name: "确认选择", exact: true }).click();
  await confirm(dialog, "PATCH", "entries/");
  await expect(cards(renamed)).toHaveCount(0);
  await page.reload({ waitUntil: "domcontentloaded" });
  await page
    .getByRole("button", { name: "打开文件夹 " + baseFolderName, exact: true })
    .click();
  await page
    .getByRole("button", { name: "打开文件夹 " + folderName, exact: true })
    .click();
  await expect(cards(renamed)).toHaveCount(1);
  const uploadName = fileName.replace("common-proof", "uploaded-proof");
  const uploadData = Buffer.from(
    "Native streamed upload proof.\n".repeat(40000),
  );
  const commands = [];
  const record = (request) => {
    if (
      new URL(request.url()).pathname !== "/v1/core/rpc" ||
      request.method() !== "POST"
    )
      return;
    const body = request.postDataJSON();
    if (body.method?.startsWith("resource.upload."))
      commands.push({ method: body.method, offset: body.params?.offset });
  };
  page.on("request", record);
  const [finished] = await Promise.all([
    page.waitForResponse(
      (r) =>
        new URL(r.url()).pathname === "/v1/core/rpc" &&
        r.request().method() === "POST" &&
        r.request().postDataJSON().method === "resource.upload.finish",
    ),
    page.getByLabel("选择要上传的文件", { exact: true }).setInputFiles({
      name: uploadName,
      mimeType: "text/plain",
      buffer: uploadData,
    }),
  ]);
  expect(finished.status()).toBe(200);
  await expect(cards(uploadName)).toHaveCount(1);
  page.off("request", record);
  expect(
    commands.filter((c) => c.method === "resource.upload.append"),
  ).toHaveLength(2);
  steps.push({ uploadName, byteSize: uploadData.length, commands });
  const { unzipSync } = createRequire(resolve("repos/fpl-core/package.json"))(
    "fflate",
  );
  const download = page.waitForEvent("download");
  await page.locator('summary[aria-label="更多操作"]').click();
  await page
    .getByRole("menuitem", { name: "导出当前目录", exact: true })
    .click();
  const archive = await download;
  expect(archive.suggestedFilename()).toBe("files.zip");
  const archivePath = resolve(output, "library-export.zip");
  await archive.saveAs(archivePath);
  const members = unzipSync(await readFile(archivePath));
  expect(Object.keys(members).sort()).toEqual([renamed, uploadName].sort());
  expect(Buffer.from(members[renamed]).toString("utf8")).toBe(
    "Native Go public file proof.",
  );
  expect(Buffer.from(members[uploadName]).equals(uploadData)).toBe(true);
  steps.push({
    action: "download-real-library-archive",
    members: Object.keys(members),
    originalAndUploadBytesVerified: true,
  });
  await page.screenshot({
    path: resolve(output, "archive-export.png"),
    fullPage: true,
  });

  await page.screenshot({
    path: resolve(output, "file-changes.png"),
    fullPage: true,
  });
  await menu(renamed, "从文件管理移除");
  dialog = page.getByRole("dialog", { name: "移除文件", exact: true });
  await expect(dialog).toContainText("原件会保留");
  await confirm(dialog, "DELETE", "entries/");
  await expect(cards(renamed)).toHaveCount(0);
  await menu(uploadName, "从文件管理移除");
  dialog = page.getByRole("dialog", { name: "移除文件", exact: true });
  await confirm(dialog, "DELETE", "entries/");
  await expect(cards(uploadName)).toHaveCount(0);
  await page.getByRole("button", { name: "文件管理", exact: true }).click();
  await page
    .getByRole("button", { name: "打开文件夹 " + baseFolderName, exact: true })
    .click();
  await menu(folderName, "删除空文件夹");
  dialog = page.getByRole("dialog", { name: "移除文件", exact: true });
  await confirm(dialog, "DELETE", "folders/");
  await page.getByRole("button", { name: "文件管理", exact: true }).click();
  await menu(baseFolderName, "删除空文件夹");
  dialog = page.getByRole("dialog", { name: "移除文件", exact: true });
  await confirm(dialog, "DELETE", "folders/");
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(cards(folderName)).toHaveCount(0);
  await expect(cards(renamed)).toHaveCount(0);
  await page.screenshot({
    path: resolve(output, "file-removal.png"),
    fullPage: true,
  });
  steps.push({
    operation:
      "create folder, rename/move file, reload, hide file, remove empty folder",
    fileName,
    renamed,
    folderName,
  });
}
