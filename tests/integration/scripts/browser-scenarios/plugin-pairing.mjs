import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import assert from "node:assert/strict";
/** The browser authorizes explicitly; credentials are read only by this isolated Host-side check. */
export async function exercisePluginPairing({
  page,
  expect,
  steps,
  output,
  fixture,
  application,
}) {
  const credential = async () =>
    JSON.parse(await readFile(fixture.credentialFile, "utf8"));
  const readPath =
    "/v1/" +
    application +
    (application === "thought-workshop" ? "/knowledge-bases" : "/projects");
  const request = (token, path = readPath, method = "GET") =>
    fetch(fixture.origin + path, {
      method,
      headers: {
        Authorization: "Bearer " + token,
        ...(method === "POST" ? { "Content-Type": "application/json" } : {}),
      },
      ...(method === "POST" ? { body: "{}" } : {}),
    });
  const initial = await credential();
  assert.equal((await request(initial.token)).status, 200);
  await page.goto(
    fixture.origin + "/core/integrations?kind=application-plugin",
    { waitUntil: "domcontentloaded" },
  );
  const card = page.getByRole("region", { name: "本应用 DSH 插件连接" });
  await expect(card.getByRole("status")).toHaveText("已授权 · 读写");
  await card.getByRole("button", { name: "撤销插件连接", exact: true }).click();
  await expect(card.getByRole("status")).toHaveText("尚未授权");
  assert.equal(
    (await request(initial.token)).status,
    401,
    "revoked token remained valid",
  );
  await card.getByRole("checkbox").check();
  await card.getByRole("button", { name: "授权插件连接", exact: true }).click();
  await expect(card.getByRole("status")).toHaveText("已授权 · 只读");
  const readOnly = await credential();
  assert.notEqual(readOnly.token, initial.token);
  assert.equal((await request(readOnly.token)).status, 200);
  assert.equal(
    (await request(readOnly.token, readPath, "POST")).status,
    403,
    "read-only credential allowed mutation",
  );
  await card.getByRole("checkbox").uncheck();
  await card.getByRole("button", { name: "重新授权插件", exact: true }).click();
  await expect(card.getByRole("status")).toHaveText("已授权 · 读写");
  const current = await credential();
  assert.notEqual(current.token, readOnly.token);
  assert.equal(
    (await request(readOnly.token)).status,
    401,
    "rotation retained old credential",
  );
  assert.equal((await request(current.token)).status, 200);
  assert.equal(
    (await request(current.token, "/v1/core/identity/me")).status,
    403,
    "plugin accessed Core management",
  );
  await page.screenshot({
    path: resolve(output, "plugin-pairing.png"),
    fullPage: true,
  });
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(card.getByRole("status")).toHaveText("已授权 · 读写");
  steps.push({
    action: "browser-plugin-pair-revoke-readonly-rotate",
    revokedCredentialRejected: true,
    readOnlyMutationRejected: true,
    coreManagementDenied: true,
    credentialsInReport: false,
  });
}
