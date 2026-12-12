import { expect, test, type Page } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";

let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "model-history",
    `
    import { configureCorePlatform } from "@platform/embedded";
    import { ApiError } from "@platform/api/client";
    import { getModelTestConversation, getLogs, getLog, getLogStats, deleteLog, batchDeleteLogs, downloadLogReproduction } from "@features/models/api";
    import { emptyLogFilters } from "@features/models/logs/modelCallLogPresentation";
    configureCorePlatform({apiPrefix:"/v1/core",routePrefix:"/core",csrfCookie:"csrf"});
    const operations = {
      list:()=>getLogs(emptyLogFilters), stats:getLogStats, detail:()=>getLog("entry"),
      conversation:()=>getModelTestConversation("older"),
      remove:()=>deleteLog("entry"), batch:()=>batchDeleteLogs(["entry"]),
      zip:async()=> (await downloadLogReproduction("entry")).text(),
    };
    window.exercise = async name => {
      try { return { data: await operations[name]() }; }
      catch(error) { return {message:error.message, name:error.name, status:error instanceof ApiError ? error.status : undefined}; }
    };
  `,
  );
});
test.afterAll(async () => fixture?.close());
test.beforeEach(async ({ page }) => {
  await page.goto(fixture.url);
});
const run = (page: Page, name: string) =>
  page.evaluate((name) => (window as any).exercise(name), name);

test("缺失的日志接口和旧会话提示真实状态，HTML 不作为数据或下载", async ({
  page,
}) => {
  const requests: string[] = [];
  await page.route("**/v1/core/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    requests.push(route.request().method() + " " + path);
    if (path.endsWith("llm-call-logs"))
      return route.fulfill({ status: 404, body: "404 page not found" });
    if (path.endsWith("/stats")) return route.fulfill({ status: 405 });
    return route.fulfill({
      contentType: "text/html; charset=utf-8",
      body: "<!DOCTYPE html><html><body>app</body></html>",
    });
  });
  expect((await run(page, "list")).message).toContain("调用日志");
  expect((await run(page, "stats")).message).toContain("调用日志");
  expect((await run(page, "conversation")).message).toContain("旧测试记录");
  expect((await run(page, "detail")).message).toContain("调用日志");
  expect((await run(page, "zip")).message).toContain("复现包");
  for (const name of ["remove", "batch"])
    expect((await run(page, name)).message).toContain("刷新");
  expect(requests).toEqual([
    "GET /v1/core/llm-call-logs",
    "GET /v1/core/llm-call-logs/stats",
    "GET /v1/core/model-test/conversations/older",
    "GET /v1/core/llm-call-logs/entry",
    "GET /v1/core/llm-call-logs/entry/reproduction-bundle",
    "DELETE /v1/core/llm-call-logs/entry",
    "POST /v1/core/llm-call-logs/batch-delete",
  ]);
});

test("保留宿主的真实结果，区分能力缺失、权限和业务错误", async ({ page }) => {
  const responses = [
    { status: 503, json: { code: "capability_unavailable" } },
    {
      status: 403,
      json: { code: "insufficient_permission", detail: "本账号无权查看" },
    },
    { status: 401, json: { code: "expired", detail: "登录已失效" } },
    {
      status: 404,
      json: { code: "conversation_not_found", detail: "记录已移除" },
    },
    { status: 503, json: { code: "offline", detail: "连接中断" } },
    { status: 200, body: "not valid json" },
    { status: 200, json: { messages: [{ text: "example" }] } },
    { status: 200, json: { items: [], total: 0 } },
    { status: 200, contentType: "application/zip", body: "PK-demo" },
    { status: 204 },
  ];
  await page.route("**/v1/core/**", (route) =>
    route.fulfill(responses.shift()!),
  );
  expect((await run(page, "list")).message).toContain("调用日志");
  for (const [status, message] of [
    [403, "本账号无权查看"],
    [401, "登录已失效"],
    [404, "记录已移除"],
    [503, "连接中断"],
  ]) {
    expect(await run(page, "conversation")).toMatchObject({ message, status });
  }
  expect((await run(page, "conversation")).name).toBe("SyntaxError");
  expect((await run(page, "conversation")).data).toEqual({
    messages: [{ text: "example" }],
  });
  expect((await run(page, "list")).data).toEqual({ items: [], total: 0 });
  expect((await run(page, "zip")).data).toBe("PK-demo");
  expect((await run(page, "remove")).message).toBeUndefined();
  expect(responses).toHaveLength(0);
});

test("限流、业务详情与网络错误保持原意，删除请求不会自动重试", async ({
  page,
}) => {
  let calls = 0;
  await page.route("**/v1/core/**", (route) => {
    switch (++calls) {
      case 1:
        return route.fulfill({ status: 429, json: { detail: "请稍后再试" } });
      case 2:
        return route.fulfill({ status: 404, json: { detail: "记录已经清除" } });
      case 3:
        return route.fulfill({
          status: 501,
          json: { code: "not_implemented" },
        });
      case 4:
        return route.fulfill({
          status: 200,
          contentType: "text/html",
          body: "<!-- shell --><div id='app' />",
        });
      default:
        return route.abort("failed");
    }
  });
  expect(await run(page, "list")).toMatchObject({
    status: 429,
    message: "请稍后再试",
  });
  expect(await run(page, "detail")).toMatchObject({
    status: 404,
    message: "记录已经清除",
  });
  expect(await run(page, "stats")).toMatchObject({
    status: 501,
    message: expect.stringContaining("调用日志暂不可用"),
  });
  expect((await run(page, "zip")).message).toContain("复现包暂不可用");
  expect((await run(page, "batch")).name).toBe("TypeError");
  expect(calls).toBe(5);
});
