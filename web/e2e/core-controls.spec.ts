import { expect, test } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "core-controls",
    `
    import React, { StrictMode, useState } from "react";
    import { createRoot } from "react-dom/client";
    import * as Tooltip from "@radix-ui/react-tooltip";
    import "@fpl/theme/base.css";
    import "@app/styles.css";
    import { ConfirmDialog } from "@shared/ui/ConfirmDialog";
    import { TextInputDialog } from "@shared/ui/TextInputDialog";
    import { CustomSelect } from "@shared/ui/CustomSelect";
    import "@features/models/logs/call-logs.css";
    import { LogFilterDrawer } from "@features/models/logs/LogFilters";
    import { emptyLogFilters } from "@features/models/logs/modelCallLogPresentation";
    import { CatalogDialog } from "@features/models/catalog/CatalogDialog";
    import { UsageIndicators } from "@features/assistant/ui/UsageIndicators";

    function Sample() {
      const [active, open] = useState("");
      const [pending, save] = useState(false);
      const [value, change] = useState("a");
      const [filters, apply] = useState({ ...emptyLogFilters, page: 4 });
      const close = () => open("");
      return <>
        <button onClick={() => open("confirm")}>操作</button>
        <button onClick={() => open("password")}>连接</button>
        <button onClick={() => open("catalog")}>目录</button>
        <button onClick={() => open("dates")}>日期范围</button>
        {active === "dates" && <LogFilterDrawer filters={filters} models={[]}
          onChange={apply} onClose={close} onReset={() => apply(emptyLogFilters)} />}
        <output>{[filters.from, filters.to, filters.page].join("/")}</output>
        <section id="assistant" />
        <ConfirmDialog open={active === "confirm"} title="删除对话" description="此操作不可撤销"
          className="assistant-delete" portalContainer={document.getElementById("assistant")}
          confirmLabel="删除" pending={pending} onCancel={close} onConfirm={() => save(true)} />
        <TextInputDialog open={active === "password"} title="连接验证" label="密码" inputType="password"
          confirmLabel="启用连接" error="请核对凭据" pending={pending} onCancel={close}
          onConfirm={text => {change(text); save(true)}} />
        <pre>{value}</pre>
        {active === "catalog" && <CatalogDialog title="编辑模型" onClose={close} onSave={() => {}}>
          <div style={{ width:190 }}>
            <CustomSelect ariaLabel="模型" value={value} onChange={change} options={[
              {value:"a", label:"本地"}, {value:"b", label:"离线", disabled:true},
              {value:"c", label:"远端"}
            ]} />
          </div>
        </CatalogDialog>}
        <div style={{position:"fixed", bottom:16, right:16}}>
          <Tooltip.Provider><UsageIndicators runs={[]} active={null} /></Tooltip.Provider>
        </div>
      </>;
    }
    createRoot(document.getElementById("root")).render(<StrictMode><Sample /></StrictMode>);
  `,
  );
});
test.afterAll(async () => fixture?.close());
test.beforeEach(async ({ page }) => {
  await page.goto(fixture.url);
});

test("Core keeps its portal, destructive action and pending indicator", async ({
  page,
}) => {
  const opener = page.getByRole("button", { name: "操作" });
  await opener.click();
  const dialog = page
    .locator("#assistant")
    .getByRole("alertdialog", { name: "删除对话" });
  await expect(dialog).toHaveAccessibleDescription("此操作不可撤销");
  await expect(dialog).toHaveClass(/assistant-delete/);
  const confirm = dialog.getByRole("button", { name: "删除" });
  await expect(confirm).toBeFocused();
  await expect(confirm.locator("svg")).toHaveCount(0);
  await expect(confirm).toHaveClass(/danger/);
  const height = await page
    .locator("html")
    .evaluate((node) =>
      getComputedStyle(node).getPropertyValue("--ui-control-height").trim(),
    );
  await expect(confirm).toHaveCSS("min-height", height);
  await page.keyboard.press("Tab");
  await expect(
    dialog.getByRole("button", { name: "关闭确认弹窗" }),
  ).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
  await opener.click();
  await confirm.click();
  await expect(dialog.getByRole("status")).toHaveClass(/fpl-loading--inline/);
  await expect(dialog.getByRole("status")).toContainText("处理中…");
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
});

test("connection password keeps whitespace, validation and loading feedback", async ({
  page,
}) => {
  await page.getByRole("button", { name: "连接" }).click();
  const dialog = page.getByRole("dialog", { name: "连接验证" });
  const input = dialog.getByLabel("密码");
  await expect(input).toBeFocused();
  await expect(input).toHaveAttribute("type", "password");
  await expect(input).toHaveAccessibleDescription("请核对凭据");
  await expect(input).toHaveAttribute("aria-invalid", "true");
  await expect(dialog.getByRole("button", { name: "启用连接" })).toBeDisabled();
  await input.dispatchEvent("keydown", { key: "Escape", isComposing: true });
  await input.fill("  xyz  ");
  await input.press("Enter");
  await expect(page.locator("pre")).toHaveJSProperty("textContent", "  xyz  ");
  await expect(dialog.getByRole("status")).toHaveClass(/fpl-loading--inline/);
  await expect(dialog.getByRole("status")).toContainText("保存中…");
  await expect(input).toBeDisabled();
});

test("select handles Escape before the catalog dialog and restores focus", async ({
  page,
}) => {
  const opener = page.getByRole("button", { name: "目录" });
  await opener.click();
  const dialog = page.getByRole("dialog", { name: "编辑模型" });
  const close = dialog.getByRole("button", { name: "关闭" });
  await expect(close).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(dialog.getByRole("button", { name: "保存" })).toBeFocused();
  const trigger = dialog.getByRole("combobox", { name: "模型" });
  await trigger.press("ArrowDown");
  await expect(dialog.getByRole("option", { name: "本地" })).toBeFocused();
  await trigger.evaluate((node) => {
    node.style.width = "260px";
  });
  await expect(dialog.getByRole("listbox")).toHaveCSS("width", "260px");
  await page.keyboard.press("ArrowDown");
  await expect(dialog.getByRole("option", { name: "远端" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(trigger).toHaveAttribute("title", "远端");
  await trigger.click();
  await dialog
    .getByRole("heading")
    .dispatchEvent("pointerdown", { pointerType: "touch" });
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
  await trigger.click();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
});

test("narrow assistant usage popover remains on screen and returns focus", async ({
  page,
}) => {
  await page.setViewportSize({ width: 350, height: 640 });
  const trigger = page.getByRole("button", { name: "对话用量" });
  await trigger.click();
  const panel = page.getByRole("dialog", { name: "对话用量" });
  await expect(panel).toBeInViewport({ ratio: 1 });
  await expect(panel.getByRole("table", { name: "Token 用量" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
});

test("date fields keep partial keyboard input and let the drawer validate the range", async ({
  page,
}) => {
  const trigger = page.getByRole("button", { name: "日期范围" });
  await trigger.click();
  const from = page.getByRole("textbox", { name: "开始日期" });
  const to = page.getByRole("textbox", { name: "结束日期" });
  const apply = page.getByRole("button", { name: "应用筛选" });
  await expect(from).toHaveAttribute("placeholder", "YYYY-MM-DD");
  await expect(from).toHaveAttribute("inputmode", "numeric");
  await expect(from).toHaveAttribute("maxlength", "10");
  await expect(from.locator("..")).toHaveCSS("min-height", "40px");
  await expect(from.locator("..").locator("svg")).toHaveAttribute(
    "aria-hidden",
    "true",
  );
  await from.pressSequentially("x20a26/--");
  await expect(from).toHaveValue("2026--");
  await from.clear();
  await from.pressSequentially("2026-01-021");
  await expect(from).toHaveValue("2026-01-02");
  await from.press("Tab");
  await expect(to).toBeFocused();
  await to.fill("2026-01-01");
  await expect(page.getByRole("alert")).toHaveText("开始日期不能晚于结束日期");
  await expect(apply).toBeDisabled();
  await to.fill("2026-01-03");
  await apply.click();
  await expect(page.locator("output")).toHaveText("2026-01-02/2026-01-03/1");
  await expect(trigger).toBeFocused();
});
