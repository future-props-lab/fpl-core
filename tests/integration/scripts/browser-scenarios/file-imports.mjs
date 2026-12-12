import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { coreRequire } from "../browser-dependencies.mjs";
import { fileInputs } from "../file-inputs.mjs";
import { resolve } from "node:path";

/** Actual browser imports through each app's authenticated SDK gateway; no substituted routes. */
export async function exerciseFileImports({
  page,
  expect,
  steps,
  output,
  fixture,
}) {
  const { zipSync } = coreRequire("fflate");
  const text = "目录导入的真实文本。\n";
  const binary = Buffer.from("Native imported original bytes.\n".repeat(40000));
  const publicFolderName = await fileInputs(page.context(), fixture).createFolder();
  const sourceName = "目录导入-原件";
  const source = resolve(output, sourceName);
  await mkdir(resolve(source, "子目录"), { recursive: true });
  await writeFile(resolve(source, "说明.txt"), text);
  await writeFile(resolve(source, "子目录", "原件.bin"), binary);
  const zip = Buffer.from(
    zipSync({
      "空目录/": new Uint8Array(),
      "归档目录/归档说明.txt": Buffer.from("ZIP 导入的真实文本。"),
      "归档目录/原件.bin": binary,
    }),
  );
  await page.goto(fixture.origin + "/core/files", {
    waitUntil: "domcontentloaded",
  });
  await page
    .getByRole("button", {
      name: "打开文件夹 " + publicFolderName,
      exact: true,
    })
    .click();
  const importReply = async (kind, action) => {
    const [response] = await Promise.all([
      page.waitForResponse(
        (r) =>
          r.request().method() === "POST" &&
          new URL(r.url()).pathname ===
            "/v1/core/file-library/" + kind + "-imports",
      ),
      action(),
    ]);
    expect(response.status()).toBe(200);
    const result = await response.json();
    expect(result.files).toBe(2);
    const receipt = await page.evaluate(async (id) => {
      const r = await fetch("/v1/core/file-library/imports/" + id, {
        credentials: "include",
      });
      return { status: r.status, body: await r.json() };
    }, result.request_id);
    expect(receipt.status).toBe(200);
    expect(receipt.body.status).toBe("completed");
    expect(receipt.body.result).toEqual(result);
    steps.push({ action: kind + "-import", ...result, receiptVerified: true });
  };
  await importReply("directory", () =>
    page
      .getByLabel("选择要导入的文件夹", { exact: true })
      .setInputFiles(source),
  );
  await page
    .getByRole("button", { name: "打开文件夹 " + sourceName, exact: true })
    .click();
  await page
    .getByRole("button", { name: "预览 说明.txt", exact: true })
    .click();
  const preview = page.getByRole("dialog", { name: "说明.txt", exact: true });
  await expect(preview.locator("pre")).toHaveText(text);
  await page.screenshot({
    path: resolve(output, "directory-import.png"),
    fullPage: true,
  });
  await preview
    .getByRole("button", { name: "关闭说明.txt", exact: true })
    .click();
  await page
    .getByRole("button", { name: "打开文件夹 子目录", exact: true })
    .click();
  const verifyDownload = async (filename) => {
    await page
      .locator('summary[aria-label="' + filename + ' 的更多操作"]')
      .click();
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("menuitem", { name: "下载", exact: true }).click(),
    ]);
    const target = resolve(output, "imported-" + steps.length + ".bin");
    await download.saveAs(target);
    expect(download.suggestedFilename()).toBe(filename);
    const actual = await readFile(target);
    expect(actual.equals(binary)).toBe(true);
    steps.push({
      action: "verify-imported-original",
      bytes: actual.length,
      sha256: createHash("sha256").update(actual).digest("hex"),
    });
  };
  await verifyDownload("原件.bin");
  await page.reload({ waitUntil: "domcontentloaded" });
  await page
    .getByRole("button", {
      name: "打开文件夹 " + publicFolderName,
      exact: true,
    })
    .click();
  await importReply("archive", () =>
    page
      .getByLabel("选择 ZIP 归档", { exact: true })
      .setInputFiles({
        name: "真实归档.zip",
        mimeType: "application/zip",
        buffer: zip,
      }),
  );
  await expect(
    page.getByRole("button", { name: "打开文件夹 空目录", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "打开文件夹 归档目录", exact: true })
    .click();
  await verifyDownload("原件.bin");
  await page
    .getByRole("button", { name: "预览 归档说明.txt", exact: true })
    .click();
  await expect(
    page
      .getByRole("dialog", { name: "归档说明.txt", exact: true })
      .locator("pre"),
  ).toHaveText("ZIP 导入的真实文本。");
  await page.screenshot({
    path: resolve(output, "archive-import.png"),
    fullPage: true,
  });
}
