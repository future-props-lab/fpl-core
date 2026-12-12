import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "model-catalog-ownership",
    `
    import React from "react";
    import { createRoot } from "react-dom/client";
    import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
    import { configureCorePlatform, CoreWorkspace } from "../../../src/embedded";
    import { ModelServicePage } from "@features/models/catalog/ModelServicePage";
    const readOnly = location.search === "?readonly";
    configureCorePlatform({ apiPrefix: "/v1/core", routePrefix: "/core", csrfCookie: "workshop_csrf" });
    history.replaceState(null, "", "/core/model-service");
    document.cookie = "workshop_csrf=fixture-token; path=/";
    createRoot(document.getElementById("root")).render(readOnly
      ? <QueryClientProvider client={new QueryClient()}><ModelServicePage canWrite={false}/></QueryClientProvider>
      : <CoreWorkspace/>);
  `,
  );
});
test.afterAll(async () => fixture?.close());

async function mount(
  page: Page,
  mode: "readonly" | "save" | "conflict" | "denied",
) {
  let revision = 4;
  const reads: number[] = [];
  const writes: unknown[] = [];
  const providers: unknown[] = [];
  const catalog = () => ({
    revision,
    providers,
    suppliers: [],
    default_model_ids: {},
  });
  await page.route("**/v1/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === "/v1/core/identity/me")
      return route.fulfill({
        json: {
          account: {
            id: "owner",
            role: "admin",
            username: "test",
            display_name: "测试",
            active: true,
            legacy: false,
            revision: 1,
          },
          permissions: [],
        },
      });
    if (request.method() === "GET") {
      if (path === "/v1/core/model-providers") {
        reads.push(revision);
        return route.fulfill({ json: catalog() });
      }
      return route.fulfill({ json: { items: [] } });
    }
    const input = request.postDataJSON();
    writes.push({
      path,
      method: request.method(),
      csrf: request.headers()["x-csrf-token"],
      input,
    });
    if (path !== "/v1/core/model-providers" || request.method() !== "POST")
      return route.abort();
    if (mode === "denied")
      return route.fulfill({
        status: 403,
        json: {
          code: "insufficient_permission",
          detail: "此账号没有维护连接的权限",
        },
      });
    revision++;
    if (mode === "conflict" && writes.length === 1)
      return route.fulfill({
        status: 409,
        json: { code: "revision_conflict", current: catalog() },
      });
    const provider = {
      id: "new",
      kind: "openai",
      name: input.name,
      base_url: input.base_url,
      enabled: true,
      has_api_key: false,
      api_key_hint: "",
      supplier_id: null,
      models: [],
    };
    providers.push(provider);
    return route.fulfill({ json: { provider, revision } });
  });
  await page.goto(fixture.url + (mode === "readonly" ? "?readonly" : ""));
  await expect(
    page.getByRole("tab", { name: "接入管理", exact: true }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "接入管理", exact: true }).click();
  return { reads, writes };
}

test("read-only catalog offers no create actions on either tab", async ({
  page,
}) => {
  const { writes } = await mount(page, "readonly");
  await expect(page.getByText(/当前角色可以查看配置/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: "添加连接", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("tab", { name: "模型目录", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "添加模型", exact: true }),
  ).toHaveCount(0);
  expect(writes).toEqual([]);
});

for (const mode of ["save", "conflict", "denied"] as const) {
  test(`Core workspace connection form: ${mode}`, async ({ page }) => {
    const { reads, writes } = await mount(page, mode);
    await expect(page).toHaveURL(/\/core\/model-service$/);
    await page.getByRole("button", { name: "添加连接", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "添加接入连接" });
    const save = dialog.getByRole("button", { name: "保存", exact: true });
    await expect(save).toBeDisabled();
    const name = dialog.getByPlaceholder("例如：通用模型网关");
    await name.fill("离线连接");
    await dialog.getByLabel("服务地址").fill("https://fixture.invalid/v1");
    await save.click();
    await expect.poll(() => writes.length).toBe(1);
    expect(writes[0]).toMatchObject({
      method: "POST",
      path: "/v1/core/model-providers",
      csrf: "fixture-token",
      input: {
        name: "离线连接",
        expected_catalog_revision: 4,
        base_url: "https://fixture.invalid/v1",
      },
    });
    if (mode === "denied") {
      await expect(dialog.getByRole("alert")).toContainText(
        "此账号没有维护连接的权限",
      );
      await expect(name).toHaveValue("离线连接");
      expect(writes).toHaveLength(1);
      return;
    }
    if (mode === "conflict") {
      await expect(dialog.getByRole("alert")).toContainText(
        "目录已被其他操作更新",
      );
      await expect(name).toHaveValue("离线连接");
      await expect.poll(() => reads).toContain(5);
      expect(writes).toHaveLength(1);
      await save.click();
      await expect.poll(() => writes.length).toBe(2);
      expect(writes[1]).toMatchObject({
        input: { expected_catalog_revision: 5 },
      });
    }
    await expect(dialog).toHaveCount(0);
    await expect(
      page.getByText("离线连接", { exact: true }).first(),
    ).toBeVisible();
    expect(reads.at(-1)).toBe(mode === "save" ? 5 : 6);
    expect(writes).toHaveLength(mode === "save" ? 1 : 2);
  });
}
