import { expect, test } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "controls",
    `
    import React, { StrictMode, useState } from "react";
    import { createRoot } from "react-dom/client";
    import {
      CustomSelect, CustomColorPicker, ConfirmDialog, TextInputDialog,
      DialogLoadingContext, ViewportBounds, CompactPanelTabs,
      useDrawerFocus, useBackdropDismiss,
    } from "@fpl/controls";
    import "@fpl/controls/viewport-bounds.css";

    const options = [
      { value:"a", label:"Alpha" },
      { value:"b", label:"Beta", disabled:true },
      { value:"c", label:"Gamma" },
    ];
    function Pending({ variant, label }) {
      return <span role="status">{variant} / {label}</span>;
    }
    function Sample() {
      const [choice, setChoice] = useState("a");
      const [color, setColor] = useState("#000000");
      const [dialog, setDialog] = useState("");
      const [name, setName] = useState("");
      const close = () => setDialog("");
      const drawer = useDrawerFocus(close,dialog === "drawer",false);
      const backdrop = useBackdropDismiss(close);
      return <DialogLoadingContext value={Pending}>
        <ViewportBounds />
        <CustomSelect value={choice} options={options} onChange={setChoice}
          ariaLabel="Pick" ariaInvalid={choice==="a"} tooltip="Choose a name"/>
        <CustomColorPicker value={color} onChange={setColor} ariaLabel="Color" />
        <CompactPanelTabs value={choice} options={options} label="Tabs" onChange={setChoice}/>
        <button onClick={()=>setDialog("confirm")}>Confirm</button>
        <button onClick={()=>setDialog("text")}>Rename</button>
        <button onClick={()=>setDialog("drawer")}>Drawer</button>
        <ConfirmDialog open={dialog==="confirm"||dialog==="saving"} title="Confirm action"
          confirmLabel={location.search === "?delete" ? "删除日志" : undefined}
          description="One action" pending={dialog==="saving"} onCancel={close} onConfirm={()=>setDialog("saving")}/>
        <TextInputDialog open={dialog==="text"} label="Name" title="Edit" onCancel={close}
          onConfirm={text=>{setName(text);close()}} />
        {dialog==="drawer" && <section {...backdrop} ref={drawer}>
          {location.search === "?media" ? <>
            <select disabled aria-label="unavailable"><option>unavailable</option></select>
            <select aria-label="asset"><option>sample</option></select>
            <button>Middle</button><audio controls/><video controls/>
          </> : <><button>First</button><button>Last</button></>}
        </section>}
        <output>{[choice,color,name].join("/")}</output>
      </DialogLoadingContext>;
    }
    createRoot(document.getElementById("root")).render(<StrictMode><Sample /></StrictMode>);
  `,
  );
});
test.afterAll(async () => fixture?.close());
test.beforeEach(async ({ page }) => {
  await page.goto(fixture.url);
});

test("keyboard selection skips disabled options and restores trigger focus", async ({
  page,
}) => {
  const pick = page.getByRole("combobox", { name: "Pick" });
  await expect(pick).toHaveAttribute("aria-invalid", "true");
  await pick.hover();
  await expect(page.getByRole("tooltip")).toHaveText("Choose a name");
  await pick.press("ArrowDown");
  await expect(page.getByRole("option", { name: "Alpha" })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(page.getByRole("option", { name: "Gamma" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(pick).toBeFocused();
  await expect(pick).not.toHaveAttribute("aria-invalid", "true");
  await page.setViewportSize({ width: 1024, height: 768 });
  await expect(page.getByRole("button", { name: "Gamma" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
});

test("narrow viewports keep the picker visible and normalize hexadecimal input", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 680 });
  await expect(page.locator("html")).toHaveCSS("--visible-height", "680px");
  const color = page.getByRole("button", { name: "Color", exact: true });
  await color.click();
  const input = page.getByLabel("Color十六进制值");
  await expect(input).toBeInViewport({ ratio: 1 });
  await input.fill("#ab78ab");
  await input.press("Enter");
  await expect(color).toBeFocused();
  await expect(page.locator("output")).toHaveText("a/#AB78AB/");
});

test("dialogs restore focus, trim names and block escape while saving", async ({
  page,
}) => {
  const rename = page.getByRole("button", { name: "Rename" });
  await rename.click();
  const input = page.getByRole("textbox", { name: "Name" });
  await expect(input).toBeFocused();
  await expect(
    page.getByRole("button", { name: "确认", exact: true }),
  ).toHaveCSS("min-height", "40px");
  await input.fill("  New name  ");
  await input.press("Enter");
  await expect(rename).toBeFocused();
  await expect(page.locator("output")).toHaveText("a/#000000/New name");
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  await page.getByRole("button", { name: "确认", exact: true }).click();
  await expect(page.getByRole("alertdialog").getByRole("status")).toHaveText(
    "inline / 处理中…",
  );
  await page.keyboard.press("Escape");
  await expect(page.getByRole("alertdialog")).toBeVisible();
});

test("the workshop entry keeps its action styles and destructive icon", async ({
  page,
}) => {
  await page.goto(fixture.url + "?delete");
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  const action = page.getByRole("button", { name: "删除日志" });
  await expect(action).toBeFocused();
  await expect(action).toHaveCSS("min-height", "40px");
  await expect(action.locator("svg")).toHaveAttribute("aria-hidden", "true");
  await action.click();
  await expect(page.getByRole("alertdialog").getByRole("status")).toHaveText(
    "inline / 处理中…",
  );
  await expect(
    page.getByRole("alertdialog").locator(".danger.btn svg"),
  ).toHaveCount(0);
});

test("drawer cycles focus, ignores clicks inside and restores the opener", async ({
  page,
}) => {
  const trigger = page.getByRole("button", { name: "Drawer" });
  await trigger.click();
  const first = page.getByRole("button", { name: "First" });
  await expect(first).toBeFocused();
  await first.press("Shift+Tab");
  await expect(page.getByRole("button", { name: "Last" })).toBeFocused();
  await first.click();
  await expect(first).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
});

test("a drawer keeps native selectors and media controls in its focus order", async ({
  page,
}) => {
  await page.goto(fixture.url + "?media");
  const trigger = page.getByRole("button", { name: "Drawer" });
  await trigger.click();
  const first = page.getByRole("combobox", { name: "asset" });
  await expect(first).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(page.locator("video")).toBeFocused();
  await page.evaluate(() => document.querySelector("video")!.remove());
  await first.focus();
  await page.keyboard.press("Shift+Tab");
  await expect(page.locator("audio")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
});
