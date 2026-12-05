import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { randomUUID } from "node:crypto";
import { dirname, resolve } from "node:path";

/** A pending configuration draft must not be acknowledged as a saved window. */
export async function exerciseConfigurationGuard({
  page,
  expect,
  steps,
  output,
  fixture,
}) {
  const draftName = "不能丢失的配置草稿-" + randomUUID();
  const { binary, dataRoot } = fixture.control;
  const root = dirname(dataRoot);
  if (!binary.startsWith(root + "/") || !root.includes("/go-pages-"))
    throw Error("Requires owned native fixture");
  const cli = async (action) => {
    const { stdout } = await promisify(execFile)(
      binary,
      [action, "--data-root", dataRoot],
      { timeout: 45000, maxBuffer: 1 << 20 },
    );
    const state = JSON.parse(stdout);
    expect(state.runtime).toBe("go");
    return state;
  };
  await page.goto(fixture.origin + "/core/integrations", {
    waitUntil: "domcontentloaded",
  });
  await page.getByRole("tab", { name: "工具 API", exact: true }).click();
  await page.getByRole("button", { name: "新建工具 API", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "新建工具 API",
    exact: true,
  });
  await dialog.getByLabel("名称", { exact: true }).fill(draftName);
  let rejected = false;
  try {
    await cli("stop");
  } catch (error) {
    rejected = true;
    expect(error.stderr).toMatch(/editor|保存|停止/i);
  }
  expect(rejected).toBe(true);
  expect((await cli("status")).running).toBe(true);
  await expect(dialog.getByLabel("名称", { exact: true })).toHaveValue(
    draftName,
  );
  await page.screenshot({
    path: resolve(output, "configuration-stop-blocked.png"),
    fullPage: true,
  });
  expect((await cli("resume")).running).toBe(true);
  await expect
    .poll(() => page.locator("#root").evaluate((root) => root.inert))
    .toBe(false);
  await dialog
    .getByLabel("HTTPS 或本机回环 URL", { exact: true })
    .fill("http://127.0.0.1:1/not-executed");
  const [saved] = await Promise.all([
    page.waitForResponse(
      (r) =>
        r.request().method() === "POST" &&
        new URL(r.url()).pathname.endsWith("/integrations/tool-apis"),
    ),
    dialog.getByRole("button", { name: "保存", exact: true }).click(),
  ]);
  expect(saved.status()).toBe(201);
  await expect(dialog).toBeHidden();
  const stopped = await cli("stop");
  expect(stopped.running).toBe(false);
  expect(stopped.pid).toBe(0);
  steps.push({
    action: "configuration-draft-refuses-stop",
    rejectedWhileDirty: true,
    inputRetained: true,
    explicitResume: true,
    savedBeforeCleanStop: true,
    executed: false,
  });
}
