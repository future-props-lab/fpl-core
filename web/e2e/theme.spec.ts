import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "theme",
    `
    import React,{useState,StrictMode} from "react";
    import {createRoot} from "react-dom/client";
    import {ThemeToggle} from "@fpl/theme/react";
    import "@fpl/theme/tokens.css";
    // Track only subscriptions owned by the theme controls, including StrictMode remounts.
    const active = new Set();
    const tracked = (target, type) =>
      (target === window && ["storage", "future-props:theme-change"].includes(type)) ||
      (target instanceof MediaQueryList && target.media === "(prefers-color-scheme: dark)" && type === "change");
    for(const method of ["addEventListener","removeEventListener"]){
      const base = EventTarget.prototype[method];
      EventTarget.prototype[method] = function(type, handler, ...args) {
        if (tracked(this, type)) {
          if (method === "addEventListener") active.add(handler);
          else active.delete(handler);
        }
        return base.call(this, type, handler, ...args);
      };
    }
    window.listenerCount = () => active.size;
    function Host(){
      const [count,setCount]=useState(2);
      return <>
        <button onClick={()=>setCount(3)}>添加</button>
        <button onClick={()=>setCount(0)}>卸载</button>
        {Array.from({length:count},(_,i)=><ThemeToggle key={i} compact={i===1}/>)}
      </>;
    }
    createRoot(document.getElementById("root")).render(<StrictMode><Host/></StrictMode>);
  `,
  );
});
test.afterAll(async () => fixture?.close());

async function assertTheme(page: Page, mode: "light" | "dark", count = 2) {
  await expect(page.locator("html")).toHaveAttribute("data-theme", mode);
  await expect(
    page.getByRole("button", {
      name: mode === "dark" ? "深色" : "浅色",
      pressed: true,
    }),
  ).toHaveCount(count);
  await expect(page.locator("[data-theme-changing]")).toHaveCount(0);
}

test("theme controls synchronize across documents and release browser listeners", async ({
  page,
  context,
}) => {
  const other = await context.newPage();
  await page.emulateMedia({ colorScheme: "light" });
  await other.emulateMedia({ colorScheme: "light" });
  await page.goto(fixture.url);
  await other.goto(fixture.url);
  await assertTheme(page, "light");
  await assertTheme(other, "light");
  expect(
    await page.evaluate(() => localStorage.getItem("future_props_theme")),
  ).toBeNull();
  await page.getByRole("button", { name: "深色" }).first().click();
  await assertTheme(page, "dark");
  await assertTheme(other, "dark");
  expect(
    await other.evaluate(() => localStorage.getItem("future_props_theme")),
  ).toBe("dark");
  // Same-origin frames may also send storage events for sessionStorage.
  await page.evaluate(() => {
    window.dispatchEvent(
      new StorageEvent("storage", {
        key: "future_props_theme",
        newValue: "light",
        storageArea: sessionStorage,
      }),
    );
  });
  await assertTheme(page, "dark");
  await other.evaluate(() => localStorage.clear());
  await assertTheme(page, "light");
  await page.emulateMedia({ colorScheme: "dark" });
  await assertTheme(page, "dark");
  const listeners = () =>
    page.evaluate(() => Reflect.get(window, "listenerCount")());
  expect(await listeners()).toBeGreaterThan(0);
  await page.getByRole("button", { name: "卸载" }).click();
  await expect(page.getByRole("group", { name: "外观模式" })).toHaveCount(0);
  await expect.poll(listeners).toBe(0);
  await other.getByRole("button", { name: "浅色" }).first().click();
  await page.emulateMedia({ colorScheme: "light" });
  await page.evaluate(
    () =>
      new Promise<void>((done) =>
        requestAnimationFrame(() => requestAnimationFrame(() => done())),
      ),
  );
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
});

test("a local choice survives a later mount while browser storage is unavailable", async ({
  page,
}) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, "localStorage", {
      get() {
        throw new DOMException("blocked", "SecurityError");
      },
    });
  });
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto(fixture.url);
  await assertTheme(page, "light");
  await page.getByRole("button", { name: "深色" }).first().click();
  await assertTheme(page, "dark");
  await page.getByRole("button", { name: "添加" }).click();
  await assertTheme(page, "dark", 3);
});

test("a quota failure cannot restore an older preference over the local choice", async ({
  page,
}) => {
  await page.addInitScript(() => {
    localStorage.setItem("future_props_theme", "light");
    Storage.prototype.setItem = () => {
      throw new DOMException("quota", "QuotaExceededError");
    };
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto(fixture.url);
  await assertTheme(page, "light");
  await page.getByRole("button", { name: "深色" }).last().click();
  await assertTheme(page, "dark");
  await page.getByRole("button", { name: "添加" }).click();
  await assertTheme(page, "dark", 3);
  expect(
    await page.evaluate(() => localStorage.getItem("future_props_theme")),
  ).toBe("light");
});
