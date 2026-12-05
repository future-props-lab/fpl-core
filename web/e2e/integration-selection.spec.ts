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
import {McpPanel} from "@features/integrations/McpPanel";
const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
Reflect.set(window,"integrationClient",client);
createRoot(document.getElementById("root")!).render(
  <QueryClientProvider client={client}>
    <McpPanel canManage search="" transport="all" onSearchChange={()=>{}} onTransportChange={()=>{}} />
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
