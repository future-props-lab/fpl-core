import { test, expect, type Page } from "@playwright/test";
import { spawn, type ChildProcess } from "node:child_process";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { dirname, resolve, relative } from "node:path";
import { fileURLToPath } from "node:url";

// Component-level browser regression: the original shared component and API
// adapter run in Chrome; synthetic deferred HTTP responses isolate selection.
// This does not claim that an external MCP server or native service was tested.
const web = resolve(dirname(fileURLToPath(import.meta.url)), "..");
let child: ChildProcess;
let fixture: string;
let origin: string;
test.beforeAll(async () => {
  await mkdir(resolve(web, ".local/integration-selection"), {
    recursive: true,
  });
  fixture = await mkdtemp(resolve(web, ".local/integration-selection/case-"));
  const component = relative(
    fixture,
    resolve(web, "src/features/integrations/McpPanel"),
  );
  await writeFile(
    resolve(fixture, "index.html"),
    '<div id="root"></div><script type="module" src="./main.tsx"></script>',
  );
  await writeFile(
    resolve(fixture, "main.tsx"),
    `
import React from "react";
import {createRoot} from "react-dom/client";
import {QueryClient,QueryClientProvider} from "@tanstack/react-query";
import {McpPanel} from ${JSON.stringify(component)};
const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
Reflect.set(window,"integrationClient",client);
createRoot(document.getElementById("root")!).render(
  <QueryClientProvider client={client}>
    <McpPanel canManage search="" transport="all" onSearchChange={()=>{}} onTransportChange={()=>{}} />
  </QueryClientProvider>);
`,
  );
  const reservation = createServer();
  await new Promise<void>((done) => reservation.listen(0, "127.0.0.1", done));
  const { port } = reservation.address() as { port: number };
  await new Promise<void>((done) => reservation.close(() => done()));
  origin = `http://127.0.0.1:${port}`;
  child = spawn(
    process.execPath,
    [
      resolve(web, "node_modules/vite/bin/vite.js"),
      "--host",
      "127.0.0.1",
      "--port",
      String(port),
      "--strictPort",
    ],
    { cwd: web, stdio: ["ignore", "pipe", "pipe"] },
  );
  let startup = "";
  child.stdout?.on("data", (data) => {
    startup = (startup + String(data)).slice(-8000);
  });
  child.stderr?.on("data", (data) => {
    startup = (startup + String(data)).slice(-8000);
  });
  try {
    await expect
      .poll(
        async () => {
          try {
            return (await fetch(origin)).ok;
          } catch {
            return false;
          }
        },
        { timeout: 20000 },
      )
      .toBe(true);
  } catch (error) {
    throw new Error("Component Vite server was not ready: " + startup, {
      cause: error,
    });
  }
});
test.afterAll(async () => {
  if (child && child.exitCode === null) {
    child.kill("SIGTERM");
    await new Promise<void>((done) => child.once("exit", () => done()));
  }
  if (fixture) await rm(fixture, { recursive: true, force: true });
});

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
  await page.goto(origin + "/" + relative(web, resolve(fixture, "index.html")));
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
