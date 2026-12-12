import { expect, test } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture("navigation", `
    import React, { StrictMode, useState } from 'react';
    import { createRoot } from 'react-dom/client';
    import { NavigationProtection, useApplicationNavigation, useNavigationGuard,
      useNavigationProtection, guardedNavigation } from '@fpl/navigation';

    const ownsPath = () => true;
    function Editor() {
      const [dirty, setDirty] = useState(false);
      const [resume, setResume] = useState(null);
      const [commits, setCommits] = useState(0);
      const { path, navigate } = useApplicationNavigation("sample", ownsPath);
      const protection = useNavigationProtection();
      window.currentProtection = protection;
      useNavigationGuard(next => {
        if (!dirty) return false;
        setResume(() => next);
        return true;
      });
      return <>
        <output>{path}</output>
        <button onClick={() => setDirty(true)}>edit</button>
        <button onClick={() => navigate('/second')}>next</button>
        <button onClick={() => guardedNavigation(() => setCommits(n => n + 1), true)}>reload</button>
        <p>{commits} / {String(protection.allowsUnload())}</p>
        {resume && <>
          <button onClick={() => setResume(null)}>stay</button>
          <button onClick={() => { setResume(null); resume(); resume(); }}>confirm</button>
        </>}
      </>;
    }
    createRoot(document.getElementById('root')).render(
      <StrictMode><NavigationProtection><Editor /></NavigationProtection></StrictMode>
    );
  `);
});
test.afterAll(async () => fixture?.close());

test("a deferred document change resumes once and an ordinary link can be cancelled", async ({ page }) => {
  await page.goto(fixture.url);
  await page.getByText("edit", { exact: true }).click();
  await page.getByText("next", { exact: true }).click();
  await page.getByText("stay", { exact: true }).click();
  await expect(page).toHaveURL(fixture.url);
  await page.getByText("reload", { exact: true }).click();
  await page.getByText("confirm", { exact: true }).click();
  await expect(page.locator("p")).toHaveText("1 / true");
});

test("cancelled Back preserves the cursor and a later approval returns one entry", async ({ page }) => {
  await page.goto(fixture.url);
  await page.getByText("next", { exact: true }).click();
  await expect(page.locator("output")).toHaveText("/second");
  await page.getByText("edit", { exact: true }).click();
  await page.evaluate(() => history.back());
  await page.getByText("stay", { exact: true }).click();
  await expect(page).toHaveURL(new URL("/second", fixture.url).href);
  await page.evaluate(() => history.back());
  await page.getByText("confirm", { exact: true }).click();
  await expect(page.locator("output")).toHaveText(new URL(fixture.url).pathname);
  await expect(page.locator("p")).toHaveText("0 / false");
});

test("unmounted guards are skipped and a synchronous approval cannot stall the chain", async ({ page }) => {
  await page.goto(fixture.url);
  await expect(page.locator("output")).toBeVisible();
  const calls = await page.evaluate(() => {
    const protection = Reflect.get(window, "currentProtection") as import("@fpl/navigation").Protection;
    const calls: string[] = [];
    let release!: () => void;
    protection.register(resume => {
      calls.push("sync");
      resume();
      return true;
    });
    protection.register(resume => {
      calls.push("pending");
      release = resume;
      return true;
    });
    const remove = protection.register(() => {
      calls.push("removed");
      return false;
    });
    protection.register(() => {
      calls.push("active");
      return false;
    });
    if (protection.protect(() => calls.push("done"))) calls.push("paused");
    remove();
    release();
    release();
    return calls;
  });
  expect(calls).toEqual(["sync", "pending", "paused", "active", "done"]);
});
