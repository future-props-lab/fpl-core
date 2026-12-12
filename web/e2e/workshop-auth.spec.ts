import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "workshop-auth",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
    import { createWorkshopAuthGate, createWorkshopSessionHeaders, useAccountId,
      useAccountPermission, notifyPermissionsChanged, notifyAuthRequired } from "@shared/auth";
    import { useEditorSave } from "@shared/lifecycle";
    const cache = new QueryClient();
    const application = "synthetic";
    const { applySessionHeaders } = createWorkshopSessionHeaders({
      application, csrfCookie: "synthetic_csrf",
    });
    const { StudioAuthGate, useStudioSession } = createWorkshopAuthGate({
      application, title: "测试工坊", entryPath: "/apps/synthetic", applySessionHeaders,
      LoadingState: ({ label }) => <output>{label}</output>,
      editor: {
        request: async (path, init) => {
          if (path === "/ready")
            return Response.json({ application, capabilities: ["editor-save-barrier"] });
          if (path !== "/v1/app/editor-session") throw new Error(path);
          const item = JSON.parse(init.body);
          if (item.close) await fetch("/events/close", { method: "POST" });
          return Response.json({ phase: "idle", operation: "" });
        },
      },
    });
    function Content() {
      const session = useStudioSession();
      const owner = useAccountId();
      const writable = useAccountPermission("content.write");
      const [initial] = React.useState(() => cache.getQueryData(["preview"]) || "empty");
      const [error, showError] = React.useState("");
      useEditorSave(async () => {
        const result = await fetch("/events/save", { method: "POST" });
        if (!result.ok) throw new Error("save failed");
      });
      return <>
        <output>{owner + ":" + (writable ? "write" : "read") + ":" + initial}</output>
        <input aria-label="draft"/>
        <button onClick={() => cache.setQueryData(["preview"], owner)}>cache</button>
        <button onClick={notifyPermissionsChanged}>permissions</button>
        <button onClick={() => {window.old = session;}}>remember</button>
        <button onClick={async () => {await window.old.refresh(); await window.old.logout();
          document.body.dataset.retained = "done";}}>replay</button>
        <button onClick={() => { void Promise.all([session.logout(), session.logout()])
          .catch(reason => showError(reason.message)); }}>logout</button>
        {error && <p>{error}</p>}
      </>;
    }
    function App() {
      return <QueryClientProvider client={cache}><StudioAuthGate><Content/></StudioAuthGate></QueryClientProvider>;
    }
    window.expire = notifyAuthRequired;
    createRoot(document.getElementById("root")).render(<React.StrictMode><App/></React.StrictMode>);
  `,
  );
});
test.afterAll(async () => fixture?.close());

const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });

async function application(page: Page) {
  const requests: string[] = [];
  const state = {
    owner: "A",
    writable: true,
    failSave: false,
    failLogout: false,
  };
  await page.route("**/events/*", async (route) => {
    const name = new URL(route.request().url()).pathname.split("/").pop()!;
    requests.push(name);
    await route.fulfill({
      status: state.failSave && name === "save" ? 409 : 204,
    });
  });
  await page.route("**/v1/auth/*", async (route) => {
    const req = route.request();
    const token = req.headers()["x-csrf-token"];
    if (req.method() === "GET") {
      requests.push("identity");
      expect(token).toBeUndefined();
      return route.fulfill({
        json: {
          user: { id: state.owner },
          permission_keys: state.writable ? ["content.write"] : [],
        },
      });
    }
    requests.push("logout/" + token);
    return route.fulfill({ status: state.failLogout ? 503 : 204 });
  });
  await page.goto(fixture.url);
  await expect(page.locator("output")).toHaveText("A:write:empty");
  return { state, requests };
}

test("same-owner revocation updates permissions, an owner switch clears the draft and query cache", async ({
  page,
}) => {
  const { state, requests } = await application(page);
  const draft = page.getByLabel("draft");
  await draft.fill("A-only");
  await button(page, "cache").click();
  await button(page, "remember").click();
  state.writable = false;
  await button(page, "permissions").click();
  await expect(page.locator("output")).toHaveText("A:read:empty");
  await expect(draft).toHaveValue("A-only");
  state.owner = "B";
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.locator("output")).toHaveText("B:read:empty");
  await expect(draft).toHaveValue("");
  state.owner = "A";
  await button(page, "permissions").click();
  await expect(page.locator("output")).toHaveText("A:read:empty");
  const reads = requests.filter((item) => item === "identity").length;
  await button(page, "replay").click();
  await expect(page.locator("body")).toHaveAttribute("data-retained", "done");
  expect(requests.filter((item) => item === "identity")).toHaveLength(reads);
  expect(requests.some((item) => item.startsWith("logout"))).toBe(false);
  await expect(page.locator("output")).toHaveText("A:read:empty");
});

test("failed save blocks logout, failed logout resumes, retry uses the rotated token once", async ({
  page,
}) => {
  const { state, requests } = await application(page);
  await page.evaluate(() => {
    document.cookie = "synthetic_csrf_extra=unused";
    document.cookie = "synthetic_csrf=one%3Da";
  });
  state.failSave = true;
  requests.length = 0;
  await button(page, "logout").click();
  await expect(
    page.getByText("save failed", { exact: true }).first(),
  ).toBeVisible();
  expect(requests).toEqual(["save"]);
  state.failSave = false;
  state.failLogout = true;
  await button(page, "logout").click();
  await expect(page.getByText("应用会话尚未确认，请重试。")).toBeVisible();
  expect(requests).toEqual(["save", "save", "close", "logout/one=a"]);
  await page.evaluate(() => {
    document.cookie = "synthetic_csrf=two";
  });
  state.failLogout = false;
  await button(page, "logout").click();
  await expect(page.getByRole("heading", { name: "测试工坊" })).toBeVisible();
  expect(requests.slice(4)).toEqual(["save", "close", "logout/two"]);
});

test("repeated expiry while signed out still permits a fresh sign-in", async ({
  page,
}) => {
  await application(page);
  let attempts = 0;
  await page.route("**/v1/app/login", (route) => {
    attempts++;
    return route.fulfill({ status: 503 });
  });
  for (let count = 0; count < 3; count++) {
    await page.evaluate(() =>
      window.dispatchEvent(new Event("future-props:auth-required")),
    );
    await expect(page.getByRole("status")).toHaveText(
      "登录已失效，请重新通过 Core 登录。",
    );
  }
  await button(page, "使用 Core 账号登录").click();
  await expect(page.getByRole("status")).toHaveText(
    "应用会话尚未确认，请重试。",
  );
  expect(attempts).toBe(1);
});
