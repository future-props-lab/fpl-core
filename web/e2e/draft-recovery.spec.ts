import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "draft-recovery",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { guardedNavigation, NavigationProtection } from "@fpl/navigation";
    import { useUnsavedNavigation } from "@fpl/navigation/draft";
    import { ConfirmDialog } from "@fpl/controls";
    import { PageErrorBoundary } from "@fpl/controls/page-recovery";

    window.blocked = () => !window.dispatchEvent(new Event("beforeunload", {cancelable:true}));
    function Editor({scope,dirty,busy}) {
      const props = useUnsavedNavigation({scope,dirty,busy,title:"尚未保存",description:"离开会丢失修改"});
      React.useLayoutEffect(()=>{ window.confirmDraft = props.onConfirm; });
      return <ConfirmDialog {...props}/>;
    }
    function Broken({kind}) {
      if(kind==="string") throw "<strong>失败</strong>";
      if(kind==="long") throw new Error("x".repeat(600));
      throw null;
    }
    function App(){
      const [editor,update]=React.useState({scope:"A",dirty:true,busy:false});
      const [log,setLog]=React.useState([]);
      const go=(name,documentNavigation=false)=>guardedNavigation(()=>{
        const blocked=window.blocked();
        setLog(previous=>[...previous,name+(blocked?"!":"")]);
      },documentNavigation);
      const kind=location.hash.slice(1);
      return <>
        <output>{log.join(",")}</output>
        <button onClick={()=>go("route")}>route</button>
        <button onClick={()=>go("next")}>next</button>
        <button onClick={()=>update({...editor,scope:"B"})}>switch</button>
        <button onClick={()=>update({...editor,busy:true})}>saving</button>
        <button onClick={()=>update({...editor,busy:false,dirty:false})}>saved</button>
        <button onClick={()=>update(null)}>unmount</button>
        {editor && <Editor {...editor}/>}
        {kind && <PageErrorBoundary onRecover={home=>go(home?"home":"reload",true)}>
          <Broken kind={kind}/>
        </PageErrorBoundary>}
      </>;
    }
    createRoot(document.getElementById("root")).render(
      <React.StrictMode><NavigationProtection><App/></NavigationProtection></React.StrictMode>
    );
  `,
  );
});
test.afterAll(async () => fixture?.close());

const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const blocked = (page: Page) =>
  page.evaluate(
    () =>
      !window.dispatchEvent(new Event("beforeunload", { cancelable: true })),
  );
const remember = async (page: Page) => {
  const callback = await page.evaluateHandle(
    () => (window as typeof window & { confirmDraft: () => void }).confirmDraft,
  );
  return () =>
    callback.evaluate((confirm) => {
      confirm();
      confirm();
    });
};

test("Only the current route, project and mounted draft can continue once", async ({
  page,
}) => {
  await page.goto(fixture.url);
  const dialog = page.getByRole("alertdialog");
  await button(page, "route").click();
  await expect(dialog).toBeVisible();
  const stale = await remember(page);
  await button(page, "switch").dispatchEvent("click");
  await expect(dialog).toHaveCount(0);
  await button(page, "route").click();
  await expect(dialog).toBeVisible();
  const replaced = await remember(page);
  await button(page, "next").dispatchEvent("click");
  await stale();
  await replaced();
  await expect(page.locator("output")).toBeEmpty();
  await (
    await remember(page)
  )();
  await expect(page.locator("output")).toHaveText("next!");
  await button(page, "route").click();
  await expect(dialog).toBeVisible();
  const unmounted = await remember(page);
  await button(page, "unmount").dispatchEvent("click");
  await expect(dialog).toHaveCount(0);
  await unmounted();
  await expect(page.locator("output")).toHaveText("next!");
  expect(await blocked(page)).toBe(false);
});

test("Saving blocks stale callbacks and Escape, then requires a fresh decision", async ({
  page,
}) => {
  await page.goto(fixture.url);
  await button(page, "route").click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  const abandon = await remember(page);
  await button(page, "saving").dispatchEvent("click");
  await expect(dialog).toContainText("请等待结果");
  await abandon();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  expect(await blocked(page)).toBe(true);
  await button(page, "saved").dispatchEvent("click");
  await expect(button(page, "继续离开")).toBeEnabled();
  await expect(page.locator("output")).toBeEmpty();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await abandon();
  expect(await blocked(page)).toBe(false);
  await button(page, "next").click();
  await expect(page.locator("output")).toHaveText("next");
});

for (const [kind, summary] of [
  ["null", "未知错误"],
  ["string", "<strong>失败</strong>"],
  ["long", "x".repeat(500)],
]) {
  test(
    "Recovery requires confirmation and respects host guards for " + kind,
    async ({ page }) => {
      await page.goto(fixture.url + "#" + kind);
      const recovery = page.getByRole("alert");
      await recovery.locator("summary").click();
      await expect(recovery.locator("pre")).toHaveText(summary);
      await button(page, "返回首页").click();
      await button(page, "留在此页").click();
      await expect(page.locator("output")).toBeEmpty();
      const home = kind === "string";
      await button(page, home ? "返回首页" : "重新加载").click();
      await button(page, "确认继续").press("Enter");
      await expect(page.locator("output")).toBeEmpty();
      await button(page, "放弃填写并继续").click();
      await expect(page.locator("output")).toHaveText(home ? "home" : "reload");
      await expect.poll(() => blocked(page)).toBe(true);
    },
  );
}
