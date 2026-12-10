import { test, expect } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "standard-models",
    `import React from 'react';import{createRoot}from'react-dom/client';import{QueryClient,QueryClientProvider}from'@tanstack/react-query';import{CoreOwnerAccess}from'@platform/auth/AccountAccess';import{ModelTestPage}from'@features/models/conversation/ModelTestPage';import '@shared/ui/theme.css';import '@app/styles.css';import '../../../src/core.css';createRoot(document.getElementById('root')).render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><CoreOwnerAccess profile={{id:"test",username:"test",display_name:"Test",role:"admin",revision:1,active:true,legacy:false}} permissions={[]}><ModelTestPage/></CoreOwnerAccess></QueryClientProvider>);`,
  );
  await mkdir(
    resolve("../.local/core-standard-protocol-20261209/screenshots"),
    { recursive: true },
  );
});
test.afterAll(async () => {
  await fixture?.close();
});
const provider = (kind: string, id: string, enabled = true) => ({
  id,
  name: id,
  kind,
  enabled,
  base_url: "http://127.0.0.1:9000/v1",
  has_api_key: false,
  api_key_hint: "",
  models: [
    {
      id: `${id}-model`,
      provider_id: id,
      slug: "latest-custom-model",
      label: "Latest",
      enabled,
      capabilities: ["chat", "vision", "image_generation", "speech_recognition"],
      categories: [],
      description: "",
      availability: enabled ? "ready" : "retired",
    },
  ],
});
const task = (status = "completed") => ({
  id: "task-once",
  request: { request_id: "receipt", prompt: "测试", capability: "chat" },
  status,
  text: status === "completed" ? "标准接口返回的文本" : "",
  result: { resources: [] },
  error: null,
  can_resume: status === "waiting_input",
});
test("通用调用保留多模态素材和扩展参数，明暗及窄屏可用", async ({ page }) => {
  let submitted: any;
  await page.route("**/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/v1/model-providers")
      return route.fulfill({
        json: {
          revision: 1,
          providers: [
            provider("openai", "gateway"),
            provider("a2a", "remote-agent"),
            provider("local_qwen_tts", "retired", false),
          ],
          suppliers: [],
          default_model_ids: {},
        },
      });
    if (path === "/v1/resources")
      return route.fulfill({
        json: {
          id: "input-once",
          name: "reference.png",
          mime_type: "image/png",
        },
      });
    if (path === "/v1/tasks" && route.request().method() === "POST") {
      submitted = route.request().postDataJSON();
      return route.fulfill({ json: task() });
    }
    return route.fulfill({ json: { items: submitted ? [task()] : [] } });
  });
  await page.goto(fixture.url);
  const modelPicker = page.getByRole("combobox", { name: "模型", exact: true });
  await modelPicker.click();
  await expect(page.getByRole("option")).toHaveCount(2);
  await page.getByRole("option", { name: /gateway/ }).click();
  await expect(modelPicker).toContainText("Latest");
  await page.getByLabel("输入", { exact: true }).fill("请解释图片");
  await page.getByLabel("输入素材").setInputFiles({
    name: "reference.png",
    mimeType: "image/png",
    buffer: Buffer.from("fixture"),
  });
  await expect(page.getByText("reference.png", { exact: true })).toBeVisible();
  await page.getByText("高级设置", { exact: true }).click();
  await page
    .getByLabel("模型参数 JSON")
    .fill('{"temperature":0.3,"custom_extension":{"quality":"high"}}');
  await page.getByRole("button", { name: "提交任务", exact: true }).click();
  await expect(page.getByText(/接口未确认参数 custom_extension/)).toBeVisible();
  expect(submitted).toBeUndefined();
  await page.getByLabel("模型参数 JSON").fill('{"temperature":0.3}');
  await page.getByRole("button", { name: "提交任务", exact: true }).click();
  await expect(page.getByText("标准接口返回的文本")).toBeVisible();
  expect(submitted.messages[0].parts).toEqual([
    { type: "image", resource_id: "input-once" },
  ]);
  expect(submitted.parameters).toEqual({temperature:0.3});
  for (const width of [1440, 390])
    for (const theme of ["light", "dark"]) {
      await page.setViewportSize({ width, height: 900 });
      await page.evaluate((theme) => {
        document.documentElement.dataset.theme = theme;
      }, theme);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      await page.screenshot({
        path: resolve(
          `../.local/core-standard-protocol-20261209/screenshots/models-${theme}-${width}.png`,
        ),
        fullPage: true,
        animations: "disabled",
      });
    }
});
test("提交响应丢失后只查询回执，远程智能体续发复用自己的标识", async ({
  page,
}) => {
  let posts = 0;
  const inputs: any[] = [];
  let waiting = false;
  let receipt = "";
  await page.route("**/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/v1/model-providers")
      return route.fulfill({
        json: {
          revision: 1,
          providers: [provider("a2a", "agent")],
          suppliers: [],
          default_model_ids: {},
        },
      });
    if (path === "/v1/tasks" && route.request().method() === "POST") {
      posts++;
      receipt = route.request().postDataJSON().request_id;
      waiting = true;
      return route.abort("failed");
    }
    if (path.endsWith("/input")) {
      inputs.push(route.request().postDataJSON());
      if (inputs.length === 1) return route.abort("failed");
      waiting = false;
      return route.fulfill({ json: task() });
    }
    if (path === "/v1/tasks")
      return route.fulfill({
        json: {
          items: waiting
            ? [
                {
                  ...task("waiting_input"),
                  request: { ...task().request, request_id: receipt },
                },
              ]
            : [],
        },
      });
    return route.fulfill({
      json: task(waiting ? "waiting_input" : "completed"),
    });
  });
  await page.goto(fixture.url);
  await page.getByLabel("输入", { exact: true }).fill("启动任务");
  await page.getByRole("button", { name: "提交任务", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "核对提交回执" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "核对提交回执" }).click();
  await expect(
    page.getByText("智能体正在等待补充信息", { exact: true }),
  ).toBeVisible();
  expect(posts).toBe(1);
  await page.getByLabel("输入", { exact: true }).fill("追加内容");
  await page.getByRole("button", { name: "补充到原智能体任务" }).click();
  await expect(
    page.getByRole("button", { name: "核对续发回执" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "核对续发回执" }).click();
  await expect(page.getByText("标准接口返回的文本")).toBeVisible();
  expect(inputs).toHaveLength(2);
  expect(inputs[0]).toEqual(inputs[1]);
});
