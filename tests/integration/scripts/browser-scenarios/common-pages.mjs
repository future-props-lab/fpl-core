import { exerciseFileChanges } from "./file-changes.mjs";
import { resolve } from "node:path";
/** Exercise shared product pages through the provider's real public HTTP surface. */
export async function exerciseCommonPages({
  page,
  expect,
  steps,
  output,
  fixture,
}) {
  const fileName = fixture.publicFileName;
  for (const [path, selector, name] of [
    ["/core/files", ".file-browser", "files"],
    ["/core/model-service", ".model-service-page", "models"],
    ["/core/integrations", ".integrations-page", "integrations"],
  ]) {
    await page.goto(fixture.origin + path, { waitUntil: "domcontentloaded" });
    await page.locator(selector).waitFor({ state: "visible", timeout: 20000 });
    if (name === "files") {
      await expect(
        page.getByRole("status", { name: "正在读取文件", exact: true }),
      ).toHaveCount(0, { timeout: 20000 });
      await expect(
        page.locator(".file-asset-item").filter({ hasText: fileName }),
      ).toHaveCount(1);
      await page
        .getByRole("button", {
          name: "预览 " + fileName,
          exact: true,
        })
        .click();
      const preview = page.getByRole("dialog", {
        name: fileName,
        exact: true,
      });
      await expect(preview.locator("pre")).toHaveText(
        "Native Go public file proof.",
      );
      await page.screenshot({
        path: resolve(output, "file-preview.png"),
        fullPage: true,
      });
      await preview
        .getByRole("button", {
          name: "关闭" + fileName,
          exact: true,
        })
        .click();
      await page.getByRole("button", { name: "项目范围" }).click();
      await expect(
        page.getByRole("radio", { name: "公共文件项目验收", exact: true }),
      ).toBeVisible();
      await page.keyboard.press("Escape");
      await exerciseFileChanges({
        page,
        expect,
        steps,
        output,
        fileName,
        baseFolderName: fixture.publicFolderName,
      });
    } else if (name === "models") {
      await expect(
        page.getByText("正在加载模型目录…", { exact: true }),
      ).toHaveCount(0, { timeout: 20000 });
    } else {
      await expect(
        page.getByRole("tabpanel").filter({ visible: true }),
      ).toBeVisible();
    }
    if (name === "integrations") {
      for (const [label, title] of [
        ["工具 API", "Synthetic tool"],
        ["MCP", "Synthetic MCP"],
        ["Skill", "Synthetic skill"],
      ]) {
        await page.getByRole("tab", { name: label, exact: true }).click();
        await expect(
          page.getByRole("tabpanel").filter({ visible: true }),
        ).toContainText(title);
        await page.screenshot({
          path: resolve(
            output,
            "integrations-" + label.replace(/ /g, "-") + ".png",
          ),
          fullPage: true,
        });
      }
    }
    await page.screenshot({
      path: resolve(output, name + ".png"),
      fullPage: true,
    });
    steps.push({
      path,
      body: (await page.locator("body").innerText()).slice(0, 2000),
    });
  }
}
