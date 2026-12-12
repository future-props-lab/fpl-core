import { test, expect, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "workshop-navigation",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { NavigationProtection, recoverPage, useNavigationGuard, useWorkshopNavigation } from "@fpl/navigation";
    import { WorkshopShell } from "@shared/shell";
    import "@shared/shell/style.css";
    const base="/apps/demo";
    history.replaceState({existing:true},"",base);
    const icon=()=> <svg data-icon="fallback"/>;
    const workshop={
      definition:{id:"demo",path:base,name:"演示",icon,brandImage:"/missing.png"},
      shellConfig:{subtitle:"工作台",navigation:[
        {page:"list",label:"列表",icon,activePages:["list"]},
        {page:"extra",label:"其他",icon,activePages:["extra"]}
      ]},
      matchPath(path){
        if(path===base)return {page:"list"};
        if(path===base+"/extra")return {page:"extra"};
        if(path.startsWith(base+"/edit/"))return {page:"editor",projectId:decodeURIComponent(path.split("/").at(-1))};
        // An intentionally permissive host matcher must not capture a sibling app.
        if(path.startsWith(base+"-"))return {page:"other"};
      },
      pathFor(page,id,doc){
        if(page==="list")return base;
        if(page==="extra")return base+"/extra";
        if(page==="editor")return base+"/edit/"+encodeURIComponent(id)+"?doc="+doc+"#current";
      }
    };
    function App(){
      const [catalog,setCatalog]=React.useState(undefined);
      const {route,navigate,go}=useWorkshopNavigation(workshop,catalog);
      const [dirty,edit]=React.useState(false);
      const [resume,ask]=React.useState(null);
      useNavigationGuard(next=>{
        if(!dirty)return false;
        ask(()=>next);
        return true;
      });
      return <WorkshopShell module={workshop} page={route?.page} navigate={navigate} onBack={()=>go("/core/")}>
        <output>{route?.page} {route?.projectId}</output>
        <button onClick={()=>navigate("editor","A/B","item")}>editor</button>
        <button onClick={()=>navigate("unknown")}>unknown</button>
        <button onClick={()=>navigate("apps")}>apps</button>
        <button onClick={()=>setCatalog("/catalog/demo")}>override</button>
        <button onClick={()=>recoverPage(true)}>recover home</button>
        <button onClick={()=>recoverPage()}>reload</button>
        <button onClick={()=>edit(true)}>dirty</button>
        <button onClick={()=>go("/apps/demo-other")}>sibling</button>
        <button onClick={()=>go("/apps/demo/missing")}>unmatched</button>
        {resume&&<>
          <button onClick={()=>ask(null)}>stay</button>
          <button onClick={()=>{ask(null);resume();resume()}}>leave</button>
        </>}
      </WorkshopShell>
    }
    createRoot(document.getElementById("root")).render(<React.StrictMode><NavigationProtection><App/></NavigationProtection></React.StrictMode>);
  `,
  );
});
test.afterAll(async () => fixture?.close());
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
test.beforeEach(async ({ page }) => {
  await page.route("**/missing.png", (request) =>
    request.fulfill({ status: 404 }),
  );
  await page.goto(fixture.url);
  await expect(page.locator("output")).toHaveText("list");
});

test("sidebar preserves the desktop choice while the 1200px rail is locked", async ({
  page,
}) => {
  await expect(page.locator("[data-icon=fallback]").first()).toBeVisible();
  const toggle = page.locator(".responsive-desktop-toggle");
  await expect(toggle).toHaveAccessibleName("收起演示导航");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  await toggle.click();
  await page.setViewportSize({ width: 1200, height: 820 });
  await expect(toggle).toBeDisabled();
  await expect(toggle).toHaveAccessibleName("窄屏下保持图标栏");
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  expect(
    await page.evaluate(() =>
      localStorage.getItem("future-props-sidebar-demo-collapsed"),
    ),
  ).toBe("false");
  await page.setViewportSize({ width: 1201, height: 820 });
  await expect(toggle).toBeEnabled();
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
  await button(page, "其他").click();
  await expect(button(page, "其他")).toHaveAttribute("aria-current", "page");
  await expect(page.locator("output")).toHaveText("extra");
});

test("encoded IDs, history ownership, unknown page and a deferred Back", async ({
  page,
}) => {
  await button(page, "editor").click();
  await expect(page.locator("output")).toHaveText("editor A/B");
  await expect(page).toHaveURL(
    new URL("/apps/demo/edit/A%2FB?doc=item#current", fixture.url).href,
  );
  const state = () => page.evaluate(() => history.state);
  expect(await state()).toMatchObject({
    existing: true,
    fplApplicationNavigation: { scope: "demo", index: 1 },
  });
  await button(page, "unknown").click();
  await expect(page.locator("output")).toHaveText("editor A/B");
  await button(page, "dirty").click();
  await page.evaluate(() => history.back());
  await button(page, "stay").click();
  await expect(page).toHaveURL(/item#current$/);
  await page.evaluate(() => history.back());
  await button(page, "leave").click();
  await expect(page.locator("output")).toHaveText("list");
  expect((await state()).fplApplicationNavigation.index).toBe(0);
});

for (const [name, target] of [
  ["apps", "/core/"],
  ["recover home", "/core/"],
  ["返回首页", "/core/"],
  ["sibling", "/apps/demo-other"],
  ["unmatched", "/apps/demo/missing"],
]) {
  test(
    name + " uses its own protected document destination",
    async ({ page }) => {
      const destination = new URL(target, fixture.url).href;
      let visits = 0;
      await page.route(destination, (request) => {
        visits++;
        return request.fulfill({
          contentType: "text/html",
          body: "<main>arrived</main>",
        });
      });
      await button(page, "dirty").click();
      await button(page, name).click();
      await button(page, "stay").click();
      expect(visits).toBe(0);
      await button(page, name).click();
      await button(page, "leave").click();
      await expect(page.locator("main")).toHaveText("arrived");
      await expect(page).toHaveURL(destination);
      expect(visits).toBe(1);
    },
  );
}

test("an explicit host directory still overrides the default", async ({ page }) => {
  const destination = new URL("/catalog/demo", fixture.url).href;
  await page.route(destination, request => request.fulfill({ body: "catalog" }));
  await button(page, "override").click();
  await button(page, "apps").click();
  await expect(page).toHaveURL(destination);
});

test("recovery refreshes the exact editor deep link only after approval", async ({ page }) => {
  await button(page, "editor").click();
  await expect(page.locator("output")).toHaveText("editor A/B");
  const deepLink = new URL(page.url());
  expect(deepLink.search + deepLink.hash).toBe("?doc=item#current");
  let reloads = 0;
  await page.route(url => url.pathname === deepLink.pathname, request => {
    reloads++;
    return request.fulfill({ contentType: "text/html", body: "<main>reloaded</main>" });
  });
  await button(page, "dirty").click();
  await button(page, "reload").click();
  await button(page, "stay").click();
  expect(reloads).toBe(0);
  await button(page, "reload").click();
  await button(page, "leave").click();
  await expect(page.locator("main")).toHaveText("reloaded");
  await expect(page).toHaveURL(deepLink.href);
  expect(reloads).toBe(1);
});
