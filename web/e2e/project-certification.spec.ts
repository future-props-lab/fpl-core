import { expect, test } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "project-certification",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { ProjectCertification } from "@fpl/account-ui/project-certification";
    const root = createRoot(document.getElementById("root"));
    document.body.style.overflow = "auto";
    const submit = () => new Promise((resolve, reject) => {
      window.fail = () => reject(Error("请重新确认"));
    });
    window.show = id => root.render(id && <ProjectCertification
      project={{ id, title: "作品" + id.repeat(56), revision: 1, is_official: false }}
      onSubmit={submit}
    />);
    window.show("A");
  `,
  );
});
test.afterAll(async () => fixture?.close());

for (const width of [1280, 360]) {
  test(`certification keyboard focus and pending dismissal at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 720 });
    await page.goto(fixture.url);
    const trigger = page.getByRole("button", { name: "标记官方作品" });
    const dialog = page.getByRole("dialog", { name: "标记官方作品" });
    const close = dialog.getByRole("button", { name: "关闭" });
    const action = dialog.getByRole("button", { name: "标记为官方" });
    await trigger.click();
    await expect(close).toBeFocused();
    await expect(dialog).toBeInViewport({ ratio: 1 });
    expect(
      await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth),
    ).toBe(true);
    await page.keyboard.press("Shift+Tab");
    await expect(action).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(close).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(trigger).toBeFocused();
    await expect(page.locator("body")).toHaveCSS("overflow", "auto");

    await trigger.click();
    await action.click();
    await expect(close).toBeDisabled();
    await expect(dialog.getByRole("button", { name: "取消" })).toBeDisabled();
    await page.keyboard.press("Escape");
    await page.mouse.click(5, 5);
    await expect(dialog).toBeVisible();
    await expect(page.locator("body")).toHaveCSS("overflow", "hidden");
    await page.evaluate(() => (window as any).fail());
    await expect(dialog.getByRole("alert")).toHaveText("请重新确认");
    await expect(action).toBeEnabled();
    await page.mouse.click(5, 5);
    await expect(trigger).toBeFocused();

    await trigger.click();
    await action.click();
    await page.evaluate(() => (window as any).show("B"));
    await expect(dialog).toHaveCount(0);
    await trigger.click();
    await page.evaluate(() => (window as any).fail());
    await expect(close).toBeFocused();
    await expect(dialog.getByRole("alert")).toHaveCount(0);
    await page.evaluate(() => (window as any).show(null));
    await expect(dialog).toHaveCount(0);
    await expect(page.locator("body")).toHaveCSS("overflow", "auto");
  });
}
