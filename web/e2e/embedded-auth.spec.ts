import { test, expect } from "@playwright/test";
import { createServer, type ViteDevServer } from "vite";
import { resolve } from "node:path";

let server: ViteDevServer;
let origin: string;

test.beforeAll(async () => {
  const root = resolve(import.meta.dirname, "..");
  server = await createServer({
    root,
    configFile: false,
    resolve: { alias: Object.fromEntries(["app", "features", "shared", "platform", "generated"].map(name => ["@" + name, resolve(root, "src", name)])) },
    server: { host: "127.0.0.1", port: 0 },
    plugins: [{
      name: "embedded-auth-fixture",
      resolveId(id) { if (id === "/embedded-auth.js") return "\0embedded-auth.js"; },
      load(id) {
        if (id !== "\0embedded-auth.js") return;
        return `import {createElement} from 'react';
          import {createRoot} from 'react-dom/client';
          import {CoreWorkspace,configureCorePlatform} from '/src/embedded.tsx';
          configureCorePlatform({apiPrefix:'/v1/core',routePrefix:'/core',csrfCookie:'test_csrf',product:{name:'演示工坊',projectsUrl:'/apps/presentation-workshop'}});
          createRoot(document.getElementById('root')).render(createElement(CoreWorkspace,{home:()=>createElement('h1',null,'恢复后的工坊')}));`;
      },
      configureServer(vite) {
        vite.middlewares.use((req, res, next) => {
          if (req.url !== "/core/") return next();
          res.setHeader("Content-Type", "text/html; charset=utf-8");
          res.end('<div id="root"></div><script type="module" src="/embedded-auth.js"></script>');
        });
      },
    }],
  });
  await server.listen();
  const address = server.httpServer!.address() as { port: number };
  origin = `http://127.0.0.1:${address.port}`;
});

test.afterAll(async () => { await server?.close(); });

test("expired embedded login offers the product login and permits retry after a login outage", async ({ page }) => {
  await page.route("**/v1/core/identity/me", route => route.fulfill({ status: 401, json: { code: "unauthorized", detail: "应用登录已失效" } }));
  let loginAttempts = 0;
  await page.route("**/v1/app/login", route => {
    expect(route.request().method()).toBe("POST");
    loginAttempts++;
    return route.fulfill(loginAttempts === 1 ? { status: 503, json: {} } : { json: { url: "/__desktop/login?state=isolated" } });
  });
  await page.route("**/__desktop/login?state=isolated", route => route.fulfill({ contentType: "text/html; charset=utf-8", body: "<h1>登录演示工坊</h1>" }));
  await page.goto(origin + "/core/");
  await expect(page.getByRole("alert")).toHaveText("登录已失效，请重新登录后继续。");
  const login = page.getByRole("button", { name: "重新登录", exact: true });
  await login.click();
  await expect(page.getByRole("alert").last()).toHaveText("暂时无法打开登录页，请稍后重试。");
  await expect(login).toBeEnabled();
  await login.click();
  await expect(page.getByRole("heading", { name: "登录演示工坊" })).toBeVisible();
  expect(loginAttempts).toBe(2);
});

test("an unavailable identity service can recover without starting a new login", async ({ page }) => {
  let attempts = 0;
  await page.route("**/v1/core/identity/me", route => {
    attempts++;
    return route.fulfill(attempts === 1 ? { status: 503, json: { detail: "账号服务暂时不可用" } } : { json: {
      account: { id: "isolated-user", username: "isolated", display_name: "测试账号", role: "user", revision: 1, active: true, legacy: false }, permissions: [],
    } });
  });
  await page.goto(origin + "/core/");
  await expect(page.getByRole("alert")).toHaveText("账号服务暂时不可用");
  await expect(page.getByRole("button", { name: "重新登录", exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "重试连接", exact: true }).click();
  await expect(page.getByRole("heading", { name: "恢复后的工坊" })).toBeVisible();
  expect(attempts).toBe(2);
});
