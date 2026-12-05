import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { randomUUID } from "node:crypto";

/** Actual form uploads and immutable version reads; no Skill execution. */
export async function exerciseSkillUploads({
  page,
  expect,
  steps,
  output,
  expectHTTPFailure,
}) {
  const { zipSync, unzipSync, strToU8 } = createRequire(
    resolve("repos/fpl-core/package.json"),
  )("fflate");
  const name = "Skill上传验收-" + randomUUID().slice(0, 8);
  const first = "实际新建 Skill 第一版。";
  const second = "实际追加 Skill 第二版。";
  const archive = (version, body) =>
    Buffer.from(
      zipSync({
        "source/SKILL.md": strToU8(
          `---\nname: ${JSON.stringify(name)}\ndescription: ${JSON.stringify("真实版本 " + version)}\n---\n# Version ${version}\n`,
        ),
        "source/docs/说明.txt": strToU8(body),
      }),
    );
  await page.getByRole("button", { name: "上传 Skill", exact: true }).click();
  const upload = page.getByRole("dialog", {
    name: "上传 Skill ZIP",
    exact: true,
  });
  const submit = async (dialog, path, expected) => {
    const response = page.waitForResponse(
      (r) =>
        r.request().method() === "POST" && new URL(r.url()).pathname === path,
    );
    await dialog
      .getByRole("button", { name: "上传并校验", exact: true })
      .click();
    const received = await response;
    expect(received.status()).toBe(expected);
    return received;
  };
  await upload.locator('input[type="file"]').setInputFiles({
    name: "invalid.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("not an archive"),
  });
  const rejected = await submit(upload, "/v1/core/integrations/skills", 422);
  expect((await rejected.json()).code).toBe("invalid_skill_archive");
  expectHTTPFailure(rejected, "Malformed ZIP rejected before creating a Skill");
  await expect(upload.getByRole("alert")).toContainText("Skill");
  await upload.locator('input[type="file"]').setInputFiles({
    name: "version1.zip",
    mimeType: "application/zip",
    buffer: archive(1, first),
  });
  const created = await submit(upload, "/v1/core/integrations/skills", 201);
  const skill = await created.json();
  expect(skill.default_version).toBe("v1");
  expect(skill.latest_version).toBe("v1");
  expect(skill.enabled).toBe(false);
  await expect(upload).toBeHidden();
  await page
    .getByRole("button", { name: `查看 ${name} 版本`, exact: true })
    .click();
  const versions = page.getByRole("dialog", {
    name: `${name} · 版本`,
    exact: true,
  });
  await expect(versions.locator(".skill-version-list article")).toHaveCount(1);
  await versions.getByRole("button", { name: "添加版本", exact: true }).click();
  const adding = page.getByRole("dialog", {
    name: `为 ${name} 添加新版本`,
    exact: true,
  });
  await adding.locator('input[type="file"]').setInputFiles({
    name: "version2.zip",
    mimeType: "application/zip",
    buffer: archive(2, second),
  });
  const appended = await submit(
    adding,
    `/v1/core/integrations/skills/${skill.id}/versions`,
    200,
  );
  const updated = await appended.json();
  expect(updated.latest_version).toBe("v2");
  expect(updated.default_version).toBe("v1");
  await expect(adding).toBeHidden();
  await expect(versions.locator(".skill-version-list article")).toHaveCount(2);
  await versions
    .getByRole("combobox", { name: "默认 Skill 版本", exact: true })
    .click();
  await page.getByRole("option", { name: "v2", exact: true }).click();
  const changed = page.waitForResponse(
    (r) =>
      r.request().method() === "PATCH" &&
      new URL(r.url()).pathname === `/v1/core/integrations/skills/${skill.id}`,
  );
  await versions.getByRole("button", { name: "设为默认", exact: true }).click();
  expect((await changed).status()).toBe(200);
  await expect(versions.getByText("v2 · 默认", { exact: true })).toBeVisible();
  const original = versions
    .locator(".skill-version-list article")
    .filter({ has: page.getByText("v1", { exact: true }) });
  const download = page.waitForEvent("download");
  await original.getByRole("button", { name: "下载 ZIP", exact: true }).click();
  const archiveDownload = await download;
  const archivePath = resolve(output, "uploaded-skill-version1.zip");
  await archiveDownload.saveAs(archivePath);
  const members = unzipSync(await readFile(archivePath));
  expect(Object.keys(members).sort()).toEqual(["SKILL.md", "docs/说明.txt"]);
  expect(Buffer.from(members["docs/说明.txt"]).toString("utf8")).toBe(first);
  await page.screenshot({
    path: resolve(output, "skill-uploaded-versions.png"),
    fullPage: true,
  });
  await versions.getByRole("button", { name: "关闭", exact: true }).click();
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "Skill", exact: true }).click();
  await page
    .getByRole("button", { name: `查看 ${name} 详情`, exact: true })
    .click();
  const details = page.getByRole("dialog", { name: "Skill 详情", exact: true });
  await expect(details.locator("pre")).toContainText("# Version 2");
  await details
    .getByRole("button", { name: "docs/说明.txt", exact: true })
    .click();
  await expect(details.locator("pre")).toHaveText(second);
  await page.screenshot({
    path: resolve(output, "skill-uploaded-default.png"),
    fullPage: true,
  });
  steps.push({
    action: "upload-immutable-skill-versions",
    id: skill.id,
    name,
    invalidArchiveRejected: true,
    versions: ["v1", "v2"],
    defaultAfterReload: "v2",
    originalVersionBytesVerified: true,
    newVersionBytesVerified: true,
    executed: false,
  });
  await details.getByRole("button", { name: "关闭", exact: true }).click();
  await page.getByRole("button", { name: `删除 ${name}`, exact: true }).click();
  const confirmation = page.getByRole("alertdialog", {
    name: "删除 Skill？",
    exact: true,
  });
  await expect(confirmation).toContainText("此操作无法撤销");
  const deleted = page.waitForResponse(
    (r) =>
      r.request().method() === "DELETE" &&
      new URL(r.url()).pathname === `/v1/core/integrations/skills/${skill.id}`,
  );
  await confirmation.getByRole("button", { name: "删除", exact: true }).click();
  const deletion = await deleted;
  expect(deletion.status()).toBe(200);
  expect(new URL(deletion.url()).searchParams.get("expected_revision")).toBe(
    "2",
  );
  await expect(confirmation).toBeHidden();
  await expect(
    page.getByRole("button", { name: `查看 ${name} 详情`, exact: true }),
  ).toHaveCount(0);
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "Skill", exact: true }).click();
  await expect(
    page.getByRole("button", { name: `查看 ${name} 详情`, exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", {
      name: "查看 Synthetic skill 详情",
      exact: true,
    }),
  ).toBeVisible();
  const oldPath = `/v1/core/integrations/skills/${skill.id}/versions/v1/content`;
  const unavailable = page.waitForResponse(
    (r) =>
      r.request().method() === "GET" && new URL(r.url()).pathname === oldPath,
  );
  const gone = await page.evaluate(async (path) => {
    const response = await fetch(path);
    return { status: response.status, problem: await response.json() };
  }, oldPath);
  expect(gone.status).toBe(404);
  expect(gone.problem.code).toBe("not_found");
  expectHTTPFailure(
    await unavailable,
    "Deleted owned Skill version is unavailable",
  );
  await page.screenshot({
    path: resolve(output, "skill-deleted.png"),
    fullPage: true,
  });
  steps.push({
    action: "delete-owned-skill",
    id: skill.id,
    expectedRevision: 2,
    reloadAbsent: true,
    originalSamplePreserved: true,
    oldArchiveStatus: 404,
  });
}
