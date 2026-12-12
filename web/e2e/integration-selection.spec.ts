import { test, expect, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";
// The original shared component runs in Chrome; deferred synthetic HTTP only isolates selection.
let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "integration-selection",
    `
import React from "react";
import {createRoot} from "react-dom/client";
import {QueryClient,QueryClientProvider} from "@tanstack/react-query";
import {ToolApiPanel} from "@features/integrations/ToolApiPanel";
import {McpPanel} from "@features/integrations/McpPanel";
const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
Reflect.set(window,"integrationClient",client);
createRoot(document.getElementById("root")!).render(
  <QueryClientProvider client={client}>
    {location.search === "?tool-apis"
      ? <ToolApiPanel canManage search="" status="all" onSearchChange={()=>{}} onStatusChange={()=>{}} />
      : <McpPanel canManage search="" transport="all" onSearchChange={()=>{}} onTransportChange={()=>{}} />}
  </QueryClientProvider>);
`,
  );
});
test.afterAll(async () => fixture?.close());

const server = (id: string) => ({
  id,
  name: id,
  description: "Synthetic MCP",
  transport: "streamable_http",
  url: "http://127.0.0.1:1/unused",
  command: "",
  arguments: [],
  cwd: "",
  timeout_ms: 30000,
  header_keys: [],
  has_bearer_token: false,
  bearer_hint: "",
  environment_keys: [],
  tags: [],
  enabled: true,
  sensitive_result: false,
  status: "unchecked",
  status_message: "",
  server_name: "",
  server_version: "",
  protocol_version: "",
  tool_count: 0,
  last_checked_at: null,
  revision: 0,
  created_at: "2026-12-04T00:00:00Z",
  updated_at: "2026-12-04T00:00:00Z",
});

async function prepare(page: Page) {
  const items = [server("A"), server("B")];
  const confirmedTools = [
    {
      id: "A-tool",
      name: "confirmed-A",
      description: "actual response fact",
      input_schema: {},
    },
  ];
  let completed = false;
  await page.route("**/v1/integrations/mcp", (route) =>
    route.fulfill({
      json: {
        items,
        overview: {
          primary_count: 0,
          failed_count: 0,
          tertiary_count: 0,
          recent: [],
        },
      },
    }),
  );
  await page.route("**/v1/integrations/mcp/*/tools", (route) =>
    route.fulfill({
      json:
        completed && route.request().url().endsWith("/mcp/A/tools")
          ? confirmedTools
          : [],
    }),
  );
  let release!: () => void;
  const finished = new Promise<void>((resolve) => {
    release = resolve;
  });
  let entered!: () => void;
  const started = new Promise<void>((resolve) => {
    entered = resolve;
  });
  await page.route("**/v1/integrations/mcp/A/validate", async (route) => {
    entered();
    await finished;
    completed = true;
    items[0] = { ...items[0], status: "healthy", tool_count: 1 };
    await route.fulfill({
      json: {
        check: { summary: "A finished" },
        server: items[0],
        tools: confirmedTools,
      },
    });
  });
  await page.goto(fixture.url);
  await page.getByRole("button", { name: "验证 A", exact: true }).click();
  await started;
  return { release };
}

test("late MCP validation cannot replace a newer tool selection", async ({
  page,
}) => {
  const pending = await prepare(page);
  await page.getByRole("button", { name: "查看 B 工具", exact: true }).click();
  const selected = page.getByRole("dialog", {
    name: "B · 已发现工具",
    exact: true,
  });
  await expect(selected).toBeVisible();
  const response = page.waitForResponse((response) =>
    response.url().endsWith("/mcp/A/validate"),
  );
  pending.release();
  await response;
  await expect(selected).toBeVisible();
  await expect(
    page.getByRole("dialog", { name: "A · 已发现工具", exact: true }),
  ).toHaveCount(0);
  await expect
    .poll(() =>
      page.evaluate(() =>
        Reflect.get(window, "integrationClient").getQueryData([
          "integrations",
          "mcp",
          "tools",
          "A",
        ]),
      ),
    )
    .toEqual([
      {
        id: "A-tool",
        name: "confirmed-A",
        description: "actual response fact",
        input_schema: {},
      },
    ]);
});

test("late MCP validation cannot reopen explicitly closed tools", async ({
  page,
}) => {
  const pending = await prepare(page);
  await page.getByRole("button", { name: "查看 A 工具", exact: true }).click();
  const selected = page.getByRole("dialog", {
    name: "A · 已发现工具",
    exact: true,
  });
  await selected.getByRole("button", { name: "关闭", exact: true }).click();
  await expect(selected).toHaveCount(0);
  const response = page.waitForResponse((response) =>
    response.url().endsWith("/mcp/A/validate"),
  );
  pending.release();
  await response;
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("current MCP validation still opens its confirmed tools", async ({
  page,
}) => {
  const pending = await prepare(page);
  pending.release();
  const selected = page.getByRole("dialog", {
    name: "A · 已发现工具",
    exact: true,
  });
  await expect(selected).toBeVisible();
  await expect(
    selected.getByRole("heading", { name: "confirmed-A", exact: true }),
  ).toBeVisible();
});

for (const kind of ["mcp", "tool-apis"]) {
  test(`${kind} keeps the tag draft, flags and original revision after a save conflict`, async ({
    page,
  }) => {
    const path = `**/v1/integrations/${kind}`;
    const item = {
      ...server("example"),
      tags: ["alpha", "beta"],
      revision: 7,
      method: "POST",
      auth_kind: "none",
      parameters_schema: {},
      query_template: {},
      body_template: null,
    };
    let reads = 0;
    await page.route(path, (route) => {
      reads++;
      return route.fulfill({
        json: { items: [item], overview: { recent: [] } },
      });
    });
    let release!: () => void;
    const pending = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route(path + "/example", async (route) => {
      await pending;
      await route.fulfill({ status: 409, json: { code: "revision_conflict" } });
    });
    await page.goto(fixture.url + "?" + kind);
    await page.getByRole("button", { name: "编辑 example" }).click();
    const dialog = page.getByRole("dialog");
    const save = dialog.getByRole("button", { name: "保存", exact: true });
    const tags = dialog.getByLabel("标签（逗号分隔）");
    await expect(tags).toHaveValue("alpha, beta");
    const draft = " alpha, , gamma,alpha, ";
    await tags.fill(draft);
    await dialog.getByRole("switch").first().click();
    await dialog.getByRole("switch").last().click();
    if (kind === "mcp") {
      const headers = dialog.getByLabel(/请求头 JSON/);
      await headers.fill("[");
      await expect(save).toBeDisabled();
      await headers.fill("{}");
    }
    await expect(tags).toHaveValue(draft);
    const request = page.waitForRequest(path + "/example");
    await save.click();
    try {
      const update = await request;
      expect(update.method()).toBe("PATCH");
      expect(update.postDataJSON()).toMatchObject({
        tags: ["alpha", "gamma", "alpha"],
        sensitive_result: true,
        enabled: false,
        expected_revision: 7,
        ...(kind === "mcp"
          ? { transport: "streamable_http" }
          : { method: "POST" }),
      });
      await expect(tags).toBeDisabled();
      await expect(dialog.getByRole("status")).toContainText("保存中");
    } finally {
      release();
    }
    await expect(dialog.getByRole("alert")).toContainText("当前输入已保留");
    await expect.poll(() => reads).toBe(2);
    await expect(tags).toHaveValue(draft);
    await expect(save).toBeEnabled();
  });
}
