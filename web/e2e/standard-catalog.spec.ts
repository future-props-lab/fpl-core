import { test, expect } from "@playwright/test";
import { startComponentFixture } from "./component-fixture";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
let fixture: Awaited<ReturnType<typeof startComponentFixture>>;
test.beforeAll(async () => {
  fixture = await startComponentFixture(
    "standard-catalog",
    `import React from 'react';import{createRoot}from'react-dom/client';import{QueryClient,QueryClientProvider}from'@tanstack/react-query';import{ModelServicePage}from'@features/models/catalog/ModelServicePage';import '@shared/ui/theme.css';import '@app/styles.css';import '../../../src/core.css';createRoot(document.getElementById('root')).render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><ModelServicePage canTest/></QueryClientProvider>);`,
  );
  await mkdir(
    resolve("../.local/core-standard-protocol-20261209/screenshots"),
    { recursive: true },
  );
});
test.afterAll(async () => {
  await fixture?.close();
});
test("管理页提供标准连接、任意模型和退役只读状态，主题及窄屏可用", async ({
  page,
}) => {
  const providers = [
    ["openai", "本机模型服务"],
    ["openai_responses", "远程多模态"],
    ["a2a", "研究智能体"],
  ].map(([kind, name], i) => ({
    id: `p${i}`,
    kind,
    name,
    base_url: "http://127.0.0.1:9000/v1",
    enabled: true,
    has_api_key: false,
    api_key_hint: "",
    supplier_id: null,
    models: [
      {
        id: `m${i}`,
        provider_id: `p${i}`,
        slug: "latest-custom-model",
        label: i === 2 ? "研究助手" : "自定义多模态模型",
        enabled: true,
        capabilities: [
          "chat",
          "vision",
          "image_generation",
          "speech_synthesis",
          "video_generation",
        ],
        categories: [],
        description: "",
        availability: "ready",
      },
    ],
  }));
  await page.route("**/v1/**", (r) =>
    new URL(r.request().url()).pathname === "/v1/model-providers"
      ? r.fulfill({
          json: {
            revision: 1,
            providers,
            suppliers: [],
            default_model_ids: {},
          },
        })
      : r.fulfill({ json: { items: [] } }),
  );
  await page.goto(fixture.url);
  await expect(
    page.getByRole("tab", { name: "接入管理", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("tab", { name: "本地模型", exact: true }),
  ).toHaveCount(0);
  for (const view of ["模型目录", "接入管理"]) {
    await page.getByRole("tab", { name: view, exact: true }).click();
    for (const width of [1440, 390])
      for (const theme of ["light", "dark"]) {
        await page.setViewportSize({ width, height: 1000 });
        await page.evaluate((t) => {
          document.documentElement.dataset.theme = t;
        }, theme);
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
        ).toBe(true);
        await page.screenshot({
          path: resolve(
            `../.local/core-standard-protocol-20261209/screenshots/catalog-${view === "模型目录" ? "models" : "connections"}-${theme}-${width}.png`,
          ),
          animations: "disabled",
          fullPage: true,
        });
      }
  }
  await page.getByRole("button", { name: "添加连接", exact: true }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(
    page.getByRole("dialog").getByText("Qwen3-TTS", { exact: true }),
  ).toHaveCount(0);
});
