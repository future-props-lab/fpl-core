import { test, expect } from "@playwright/test";
import { preview, type PreviewServer } from "vite";
import { resolve } from "node:path";

let server: PreviewServer;
let origin: string;
test.beforeAll(async () => {
  server = await preview({ root: resolve(import.meta.dirname, ".."), preview: { host: "127.0.0.1", port: 0 } });
  const address = server.httpServer.address() as { port: number };
  origin = `http://127.0.0.1:${address.port}`;
});
test.afterAll(async () => { if (server) await new Promise<void>((done, fail) => server.httpServer.close(error => error ? fail(error) : done())); });

for (const width of [1440, 390]) for (const theme of ["light", "dark"]) {
  test(`stopped import only exposes original sign-in and approval at ${width}px ${theme}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme: theme as "light" | "dark" });
    await page.addInitScript(theme => {
      localStorage.setItem("theme", theme);
      document.addEventListener("DOMContentLoaded", () => {
        document.documentElement.dataset.theme = theme;
        document.documentElement.style.colorScheme = theme;
      }, { once: true });
    }, theme);
    let signedIn = false, approved = false;
    const unexpected: string[] = [], errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.route("**/ready", route => route.fulfill({ json: { runtime: "go", mode: "source-authorization", business_available: false } }));
    await page.route("**/v1/**", async route => {
      const r = route.request(), path = new URL(r.url()).pathname;
      if (r.method() === "GET" && path === "/v1/auth/bootstrap") return route.fulfill({ json: { needs_setup: false } });
      if (r.method() === "GET" && path === "/v1/identity/me") return route.fulfill(signedIn ? { json: { account: { id: "synthetic-original-owner", username: "original", display_name: "原账号（合成验证）", role: "admin", active: true, revision: 1 }, permissions: [] } } : { status: 401, json: { code: "unauthorized" } });
      if (r.method() === "POST" && path === "/v1/identity/login") {
        expect(r.postDataJSON()).toEqual({ username: "original", password: "synthetic-password" });
        signedIn = true;
        return route.fulfill({ json: { csrf: "synthetic-csrf" }, headers: { "Set-Cookie": "core_csrf=synthetic-csrf; Path=/" } });
      }
      const base = "/v1/setup/authorizations/synthetic-request";
      if (signedIn && (r.method() === "GET" && path === base || r.method() === "POST" && path === base + "/approve")) {
        if (r.method() === "POST") {
          expect(r.headers()["x-core-csrf"]).toBe("synthetic-csrf");
          approved = true;
        }
        return route.fulfill({ json: { id: "synthetic-request", profile: "视觉历史迁入", status: approved ? "approved" : "pending", applications: [{ id: "dsh-visual-workshop", origin: "http://127.0.0.1:9361" }] } });
      }
      unexpected.push(r.method() + " " + path);
      return route.fulfill({ status: 409, json: { code: "source_import_pending" } });
    });
    await page.goto(origin + "/setup/authorize?request_id=synthetic-request");
    await expect(page.getByRole("button", { name: "登录 Core", exact: true })).toBeVisible();
    await page.getByLabel("账号", { exact: true }).fill("original");
    await page.getByLabel("密码", { exact: true }).fill("synthetic-password");
    await page.getByRole("button", { name: "登录 Core", exact: true }).click();
    await expect(page.getByRole("heading", { name: "连接应用与工坊" })).toBeVisible();
    await expect(page.getByText("历史数据正在迁入，当前仅开放登录和应用连接授权。")).toBeVisible();
    await expect(page.getByText("模型调用和工坊业务仍保持关闭。", { exact: false })).toBeVisible();
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await page.getByRole("button", { name: "授权当前账号", exact: true }).click();
    await expect(page.getByText("已批准。请回到发起连接的应用完成连接。")).toBeVisible();
    expect(approved).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.screenshot({ path: info.outputPath("source-authorization.png"), fullPage: true });
    expect(unexpected).toEqual([]);
    expect(errors).toEqual([]);
  });
}
