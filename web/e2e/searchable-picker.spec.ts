import { expect, test } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "searchable-picker",
    `
    import React, { StrictMode, useState } from "react";
    import {createRoot} from "react-dom/client";
    import * as Radix from "@radix-ui/react-dialog";
    import {createSearchablePicker} from "@fpl/controls/searchable-picker";
    import {keepPickerEscapeLocal} from "@fpl/controls/picker-keyboard";
    const {SearchablePickerDialog:Picker, SearchablePickerField:Field} = createSearchablePicker({
      LoadingState:({label})=><span role="status">{label}</span>,
      ImagePreview:({size})=><span data-size={size}/>,
      apiErrorMessage:failure=>"提交失败："+failure.message,
    });
    const choices = Array.from({length:50},(_,i)=>({
      id:String(i),label:"素材"+i,keywords:"ref-"+i,preview:"synthetic",disabled:i===2,
    }));
    const calls=window.calls=[];
    const choose=value=>{
      calls.push(value);
      return new Promise((resolve,reject)=>{window.finish=ok=>ok?resolve():reject(Error("拒绝"))});
    };
    function Host(){
      const [mode,set]=useState({key:"A",max:2});
      const [open,show]=useState(false);
      window.change=patch=>set(state=>({...state,...patch}));
      const multi=mode.multi?{confirmLabel:"提交多选",max:mode.max,allowHiddenSelection:mode.hidden,onChoose:choose}:undefined;
      const items=choices.filter(row=>!(mode.remove&&row.id==="0")).map(item=>
        mode.disable&&item.id==="0"?{...item,disabled:true}:item);
      return <>
        <button onClick={()=>show(true)}>选择</button>
        {open&&<Picker key={mode.key} title={mode.key} items={items} onChoose={choose}
          multi={multi} value="1" clearLabel="移除当前项" gallery={mode.multi}
          onClose={()=>show(false)} toolbar={<Field title="来源" items={choices} onChange={()=>{}}/>}/>}
        <Radix.Root>
          <Radix.Trigger>外层</Radix.Trigger>
          <Radix.Portal>
            <Radix.Content aria-describedby={undefined} onEscapeKeyDown={keepPickerEscapeLocal}>
              <Radix.Title>外层窗口</Radix.Title>
              <Field title="来源项目" items={choices} onChange={choose} disabled={mode.disabledField}/>
            </Radix.Content>
          </Radix.Portal>
        </Radix.Root>
      </>;
    }
    createRoot(document.getElementById("root")).render(<StrictMode><Host/></StrictMode>);
  `,
  );
});
test.afterAll(async () => fixture?.close());
test.beforeEach(async ({ page }) => {
  await page.goto(fixture.url);
  await expect(page.getByText("外层", { exact: true })).toBeVisible();
});

test("search, pagination, native nesting, backdrop and clearing", async ({
  page,
}) => {
  const trigger = page.getByRole("button", { name: "选择", exact: true });
  await trigger.click();
  const input = page.getByRole("searchbox");
  await expect(input).toBeFocused();
  await expect(page.locator('[data-size="128"]')).toHaveCount(48);
  await page.getByText(/显示更多/).click();
  await expect(page.locator('[data-size="128"]')).toHaveCount(50);
  await input.fill(" Ref-49 ");
  await expect(page.getByRole("button", { name: "素材49" })).toBeVisible();
  await input.fill("");
  await expect(page.locator('[data-size="128"]')).toHaveCount(48);
  const source = page.getByRole("button", { name: "来源", exact: true });
  await source.click();
  await expect(page.locator("dialog[open]")).toHaveCount(2);
  await page.keyboard.press("Escape");
  await expect(source).toBeFocused();
  await expect(page.locator("dialog[open]")).toHaveCount(1);
  await page.mouse.click(1, 1);
  await expect(trigger).toBeFocused();
  await trigger.click();
  await page.getByText("移除当前项").click();
  expect(await page.evaluate(() => Reflect.get(window, "calls"))).toEqual([
    null,
  ]);
  await page.evaluate(() => Reflect.get(window, "finish")(true));
  await expect(trigger).toBeFocused();
});

test("selection refresh, one submission and obsolete async results", async ({
  page,
}) => {
  await page.getByText("选择", { exact: true }).click();
  const confirm = page.locator(".searchable-picker-confirm");
  await page.getByText("素材0", { exact: true }).click();
  await page.evaluate(() => Reflect.get(window, "change")({ disable: true }));
  await expect(confirm).toBeDisabled();
  await page.evaluate(() =>
    Reflect.get(window, "change")({ disable: false, remove: true }),
  );
  await expect(confirm).toBeDisabled();
  await page.evaluate(() => Reflect.get(window, "change")({ remove: false }));
  await expect(confirm).toBeEnabled();
  for (const [key, success] of [
    ["B", true],
    ["C", false],
  ] as const) {
    await confirm.evaluate((button: HTMLButtonElement) => {
      button.click();
      button.click();
    });
    await expect(confirm).toBeDisabled();
    await page.keyboard.press("Escape");
    await page.mouse.click(2, 2);
    await expect(confirm).toBeVisible();
    await page.evaluate(
      (next) => Reflect.get(window, "change")({ key: next }),
      key,
    );
    await expect(page.getByRole("dialog", { name: key })).toBeVisible();
    await page.evaluate((ok) => Reflect.get(window, "finish")(ok), success);
    await expect(page.getByRole("searchbox")).toBeFocused();
    await expect(page.getByRole("alert")).toHaveCount(0);
    await page.getByRole("button", { name: "素材0", exact: true }).click();
  }
  expect(await page.evaluate(() => Reflect.get(window, "calls").length)).toBe(
    2,
  );
});

test("multi selection across categories, disabled items and a lowered limit", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await page.evaluate(() =>
    Reflect.get(window, "change")({ multi: true, hidden: true }),
  );
  await page.getByText("选择", { exact: true }).click();
  const submit = page.getByText("提交多选");
  await expect(page.locator('[data-size="320"]')).toHaveCount(48);
  await expect(
    page.getByRole("button", { name: "素材2", exact: true }),
  ).toBeDisabled();
  await page.getByText("素材0", { exact: true }).click();
  await page.evaluate(() => Reflect.get(window, "change")({ remove: true }));
  await page.getByText("素材1", { exact: true }).click();
  await page.getByText("素材3", { exact: true }).click();
  await expect(page.getByRole("alert")).toContainText("最多可选 2 项");
  await page.evaluate(() => Reflect.get(window, "change")({ max: 1 }));
  await expect(submit).toBeDisabled();
  await page.getByRole("button", { name: "移除 素材1" }).click();
  await submit.click();
  expect(
    await page.evaluate(() =>
      Reflect.get(window, "calls")[0].map((item: { id: string }) => item.id),
    ),
  ).toEqual(["0"]);
  await page.evaluate(() => Reflect.get(window, "finish")(false));
  await expect(page.getByRole("alert")).toHaveText("提交失败：拒绝");
  await submit.click();
  await page.evaluate(() => Reflect.get(window, "finish")(true));
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("Radix escape leaves the outer dialog and composing input intact", async ({
  page,
}) => {
  await page.getByText("外层", { exact: true }).click();
  const source = page.getByRole("button", { name: "来源项目", exact: true });
  await source.click();
  const input = page.getByRole("searchbox");
  await expect(input).toBeFocused();
  await input.dispatchEvent("keydown", {
    key: "Escape",
    code: "Escape",
    isComposing: true,
    bubbles: true,
    cancelable: true,
  });
  await expect(input).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(source).toBeFocused();
  await source.click();
  await page.getByRole("button", { name: "素材0", exact: true }).click();
  await page.getByText("确认选择").click();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog", { name: "外层窗口" })).toBeVisible();
  await page.evaluate(() => Reflect.get(window, "finish")(true));
  await expect(source).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
});
