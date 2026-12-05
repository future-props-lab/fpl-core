import { randomUUID } from "node:crypto";
import { resolve } from "node:path";

/** Configuration only: actual Go routes, no model calls, validation or remote requests. */
export async function exerciseIntegrationConfiguration({
  page,
  expect,
  steps,
  output,
  fixture,
}) {
  const secret = "synthetic-config-" + randomUUID();
  await page.goto(fixture.origin + "/core/integrations", {
    waitUntil: "domcontentloaded",
  });
  const save = async (dialog, kind, method = "POST") => {
    const [response] = await Promise.all([
      page.waitForResponse(
        (r) =>
          r.request().method() === method &&
          new URL(r.url()).pathname.includes("/integrations/" + kind),
      ),
      dialog.getByRole("button", { name: "保存", exact: true }).click(),
    ]);
    expect(response.status()).toBe(method === "POST" ? 201 : 200);
    const body = await response.json();
    expect(JSON.stringify(body)).not.toContain(secret);
    await expect(dialog).toBeHidden();
    return body;
  };
  await page.getByRole("tab", { name: "工具 API", exact: true }).click();
  const toolName = "页面工具-" + fixture.publicFileName;
  await page.getByRole("button", { name: "新建工具 API", exact: true }).click();
  let dialog = page.getByRole("dialog", { name: "新建工具 API", exact: true });
  await dialog.getByLabel("名称", { exact: true }).fill(toolName);
  await dialog
    .getByLabel("HTTPS 或本机回环 URL", { exact: true })
    .fill("http://127.0.0.1:1/not-contacted");
  await dialog.getByRole("combobox", { name: "认证方式", exact: true }).click();
  await page.getByRole("option", { name: "Bearer Token", exact: true }).click();
  await dialog.getByLabel("密钥", { exact: true }).fill(secret);
  const created = await save(dialog, "tool-apis");
  expect(created.has_secret).toBe(true);
  expect(created.status).toBe("unchecked");
  await page
    .getByRole("button", { name: "编辑 " + toolName, exact: true })
    .click();
  dialog = page.getByRole("dialog", { name: "编辑工具 API", exact: true });
  await expect(dialog.getByLabel(/^密钥/)).toHaveValue("");
  await dialog.getByLabel("说明", { exact: true }).fill("普通保存保留凭据");
  const updated = await save(dialog, "tool-apis", "PATCH");
  expect(updated.revision).toBe(1);
  expect(updated.has_secret).toBe(true);
  await page
    .getByRole("button", { name: "编辑 " + toolName, exact: true })
    .click();
  dialog = page.getByRole("dialog", { name: "编辑工具 API", exact: true });
  await dialog
    .getByRole("button", { name: "明确清除密钥", exact: true })
    .click();
  const cleared = await save(dialog, "tool-apis", "PATCH");
  expect(cleared.revision).toBe(2);
  expect(cleared.has_secret).toBe(false);
  await page.screenshot({
    path: resolve(output, "tool-api-configuration.png"),
    fullPage: true,
  });
  steps.push({
    kind: "tool-apis",
    created: true,
    blankPreserved: true,
    explicitClear: true,
    revision: cleared.revision,
    executed: false,
  });
  await page
    .getByRole("button", { name: "删除 " + toolName, exact: true })
    .click();
  let confirm = page.getByRole("alertdialog", {
    name: "删除工具 API？",
    exact: true,
  });
  const [removed] = await Promise.all([
    page.waitForResponse(
      (r) =>
        r.request().method() === "DELETE" &&
        new URL(r.url()).pathname.endsWith("/tool-apis/" + created.id),
    ),
    confirm.getByRole("button", { name: "删除", exact: true }).click(),
  ]);
  expect(removed.status()).toBe(200);
  await expect(confirm).toBeHidden();

  await page.getByRole("tab", { name: "MCP", exact: true }).click();
  await page
    .getByRole("button", { name: "查看 Synthetic MCP 工具", exact: true })
    .click();
  dialog = page.getByRole("dialog", {
    name: "Synthetic MCP · 已发现工具",
    exact: true,
  });
  await expect(
    dialog.getByRole("heading", { name: "sample", exact: true }),
  ).toBeVisible();
  await page.screenshot({
    path: resolve(output, "mcp-retained-tools.png"),
    fullPage: true,
  });
  await dialog.getByRole("button", { name: "关闭", exact: true }).click();
  const mcpName = "页面MCP-" + fixture.publicFileName;
  await page.getByRole("button", { name: "添加 MCP", exact: true }).click();
  dialog = page.getByRole("dialog", { name: "添加 MCP", exact: true });
  await dialog.getByLabel("名称", { exact: true }).fill(mcpName);
  await dialog
    .getByLabel("HTTPS 或本机回环 URL", { exact: true })
    .fill("http://127.0.0.1:1/mcp-not-contacted");
  await dialog.getByLabel("Bearer Token（可选）", { exact: true }).fill(secret);
  const mcp = await save(dialog, "mcp");
  expect(mcp.has_bearer_token).toBe(true);
  expect(mcp.tool_count).toBe(0);
  await page
    .getByRole("button", { name: "编辑 " + mcpName, exact: true })
    .click();
  dialog = page.getByRole("dialog", { name: "编辑 MCP", exact: true });
  await dialog.getByLabel("说明", { exact: true }).fill("保存不执行外部服务");
  const edited = await save(dialog, "mcp", "PATCH");
  expect(edited.has_bearer_token).toBe(true);
  expect(edited.status).toBe("unchecked");
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "MCP", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "编辑 " + mcpName, exact: true }),
  ).toBeVisible();
  await page.screenshot({
    path: resolve(output, "mcp-configuration.png"),
    fullPage: true,
  });
  await page
    .getByRole("button", { name: "删除 " + mcpName, exact: true })
    .click();
  confirm = page.getByRole("alertdialog", {
    name: "删除 MCP 服务？",
    exact: true,
  });
  const [deleted] = await Promise.all([
    page.waitForResponse(
      (r) =>
        r.request().method() === "DELETE" &&
        new URL(r.url()).pathname.endsWith("/mcp/" + mcp.id),
    ),
    confirm.getByRole("button", { name: "删除", exact: true }).click(),
  ]);
  expect(deleted.status()).toBe(200);
  await expect(confirm).toBeHidden();
  steps.push({
    kind: "mcp",
    retainedToolRead: true,
    created: true,
    credentialPreserved: true,
    reloadRetained: true,
    deleted: true,
    executed: false,
  });
}
