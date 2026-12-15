// Use only with the disposable Casdoor development stack.
const {
  chromium,
} = require("../../../presentation-workshop/web/node_modules/@playwright/test");
const { spawn, execFileSync } = require("node:child_process");
const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const { once } = require("node:events");
const { DatabaseSync } = require("node:sqlite");
const out = path.resolve(process.argv[2]);
const root = fs.mkdtempSync(path.join(out, "fixture-"));
const stack = path.resolve(__dirname, "../../../fpl-identity");
const compose = (op) =>
  execFileSync("docker", ["compose", op, "casdoor"], { cwd: stack });
const workshops = [
  ["presentation", 19364],
  ["video", 19362],
  ["visual", 19361],
  ["annotation", 19366],
  ["thought", 19363],
  ["galgame", 19365],
];
const username = "qa" + crypto.randomUUID().slice(0, 10),
  pw = crypto.randomUUID() + "Ba7!";
const account = { name: username, password: pw };
const services = new Set();
async function stop() {
  await Promise.all(
    [...services].map(async (s) => {
      if (s.exitCode === null && s.signalCode === null) {
        const done = once(s, "exit");
        s.kill("SIGTERM");
        await done;
      }
      services.delete(s);
    }),
  );
}
async function start(name, port, init, location = root) {
  const bin = path.join(out, "bin", name),
    base = "http://127.0.0.1:" + port,
    args = ["--data-root", location + "/" + name, "--port", String(port)];
  if (init) execFileSync(bin, ["init", ...args]);
  if (process.argv.includes("--web"))
    args.push("--web-root", path.join(out, "web", name));
  const proc = spawn(bin, ["serve", ...args, "--desktop-entry"], {
    env: { ...process.env, FPL_IDENTITY_ISSUER: "http://127.0.0.1:18080" },
    stdio: ["ignore", "ignore", "inherit"],
  });
  services.add(proc);
  for (let i = 0; i < 100; i++) {
    if (proc.exitCode !== null) throw Error("启动失败 " + name);
    if (
      await fetch(base + "/ready").then(
        (r) => r.ok,
        () => false,
      )
    )
      return base;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw Error("等待启动超时");
}
const tables = {
  presentation: ["presentation_projects", { document: "{}" }],
  video: ["video_editor_projects", { status: "active" }],
  visual: [
    "visual_workshop_projects",
    { kind: "story", is_official: 0, status: "active" },
  ],
  annotation: ["audio_annotation_projects", { duration_ms: 1000 }],
  thought: ["thought_knowledge_bases", { description: "sample" }],
  galgame: ["galgame_workshop_projects", { is_official: 0, status: "active" }],
};
function sampleRows(users, check = false) {
  for (const [name, [table, extra]] of Object.entries(tables)) {
    const base = path.join(root, name);
    const identity = new DatabaseSync(base + "/core/identity/identity.db", {
      readOnly: true,
    });
    const owner = identity
      .prepare("select id from users where username='local-owner'")
      .get().id;
    identity.close();
    const db = new DatabaseSync(base + "/" + name + "/service.db", {
      readOnly: check,
    });
    const files = new DatabaseSync(base + "/assets/service.db", {
      readOnly: check,
    });
    if (check) {
      const rows = db.prepare("SELECT title,owner_user_id FROM " + table).all();
      assert.equal(rows.length, 2);
      assert.equal(new Set(rows.map((x) => x.title)).size, 2);
      assert.ok(rows.every((x) => x.owner_user_id === users.get(name)));
      const entries = files
        .prepare("SELECT storage_key,owner_user_id FROM visual_assets")
        .all();
      assert.equal(entries.length, 2);
      for (const f of entries) {
        assert.equal(f.owner_user_id, users.get(name));
        assert.equal(
          fs.readFileSync(
            path.join(
              base,
              "assets/accounts",
              f.owner_user_id,
              "library/assets",
              f.storage_key,
            ),
            "utf8",
          ),
          "test",
        );
      }
    } else {
      for (const uid of [owner, users.get(name)]) {
        const asset = crypto.randomUUID(),
          leaf = crypto.randomUUID();
        const folder = path.join(
          base,
          "assets/accounts",
          uid,
          "library/assets",
        );
        fs.mkdirSync(folder, { recursive: true, mode: 0o700 });
        fs.writeFileSync(path.join(folder, leaf), "test", { mode: 0o600 });
        files
          .prepare(
            "INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,storage_key,storage_version,media_kind,mime_type,byte_size,revision,created_at,updated_at) VALUES(?,?,'sample.txt','sample.txt',?,2,'text','text/plain',4,0,datetime('now'),datetime('now'))",
          )
          .run(asset, uid, leaf);
        const row = {
          id: crypto.randomUUID(),
          owner_user_id: uid,
          title: "Sample",
          revision: 0,
          created_at: "2026-01-01 10:00:00",
          updated_at: "2026-01-01 10:00:00",
          ...extra,
        };
        if (name === "annotation") row.asset_id = asset;
        db.prepare(
          "INSERT INTO " +
            table +
            "(" +
            Object.keys(row).join(",") +
            ") VALUES(" +
            Object.keys(row)
              .map(() => "?")
              .join(",") +
            ")",
        ).run(...Object.values(row));
      }
    }
    db.close();
    files.close();
  }
}

async function merge(page, users, prior) {
  const req = {
    operation: crypto.randomUUID(),
    source: prior ? "fpl" : "local",
    roots: Object.fromEntries(workshops.map(([n]) => [n, path.join(root, n)])),
  };
  const config = path.join(root, "request.json");
  fs.writeFileSync(config, JSON.stringify(req), { mode: 0o600 });
  if (!prior) sampleRows(users);
  async function execute(expected) {
    const child = spawn(path.join(out, "bin/accounts"), [config], {
      stdio: ["pipe", "pipe", "inherit"],
    });
    const done = once(child, "exit");
    try {
      for await (const line of require("node:readline").createInterface({
        input: child.stdout,
      })) {
        if (
          /^请在本机浏览器验证(原|目标)账号 http:\/\/127\.0\.0\.1:1936[1-6]\/confirm\//.test(
            line,
          )
        ) {
          const original = line.includes("验证原账号");
          const login = original ? prior : page;
          await login.goto(line.split(" ").at(-1));
          await login
            .locator("#username")
            .fill(original ? username : account.name);
          await login
            .locator("#password")
            .fill(original ? pw : account.password);
          await login.getByRole("button", { name: /登.*录/ }).click();
          await login.getByText(/验证完成/).waitFor();
        } else if (line.includes("TRANSFER")) child.stdin.end("TRANSFER\n");
        else if (line.includes("预检") || line.includes("个项目"))
          console.log(line);
      }
      assert.equal((await done)[0], expected);
    } finally {
      if (child.exitCode === null) child.kill("SIGTERM");
    }
  }
  if (!prior && process.argv.includes("--retry")) {
    const original = path.join(root, "video/assets/service.db");
    fs.renameSync(original, original + ".paused");
    try {
      await execute(1);
    } finally {
      fs.renameSync(original + ".paused", original);
    }
    assert.equal(
      fs
        .readdirSync(path.join(root, "video"))
        .filter((x) => x.startsWith("account-transfer-")).length,
      0,
    );
    req.roots = { video: path.join(root, "video") };
    fs.writeFileSync(config, JSON.stringify(req));
  }
  await execute(0);
  sampleRows(users, true);
  for (const [n, port] of workshops) {
    const base = await start(n, port, false);
    assert.equal((await page.request.get(base + "/v1/auth/me")).status(), 401);
    await page.goto(base + "/__desktop/entry");
    await page.getByText("使用 FPL 账号登录").click();
    await page.getByText("FPL Test", { exact: true }).first().click();
    await page.waitForURL(base + "/apps/**");
    assert.equal(
      (await (await page.request.get(base + "/v1/auth/me")).json()).user.id,
      users.get(n),
    );
    console.log(n, "post-merge restart OK");
  }
}

async function enroll(page, init) {
  const subjects = new Set(),
    users = new Map();
  for (const [name, port] of workshops) {
    const base = await start(name, port, init);
    await page.goto(base + "/__desktop/entry");
    await page.getByText("使用 FPL 账号登录").click();
    if (name === "presentation") {
      await page.getByText("立即注册").click();

      for (const [key, val] of Object.entries({
        username: account.name,
        name: "FPL Test",
        password: account.password,
        confirm: account.password,
      }))
        await page.locator("#" + key).fill(val);
      await page.getByRole("button", { name: /注.*册/ }).click();
      await page.waitForURL(
        (url) =>
          url.origin === base || url.pathname === "/login/oauth/authorize",
      );
      if (!page.url().startsWith(base)) {
        await page.locator("#username").fill(account.name);
        await page.locator("#password").fill(account.password);
        await page.getByRole("button", { name: /登.*录/ }).click();
      }
    } else {
      await page.getByText("FPL Test", { exact: true }).first().click();
    }
    await page.waitForURL(base + "/apps/**");
    const me = await page.request.get(base + "/v1/auth/me");
    assert.equal(me.status(), 200);
    const user = (await me.json()).user;
    assert.equal(user.platform_role, "user");
    users.set(name, user.id);
    const db = new DatabaseSync(
      root + "/" + name + "/core/identity/identity.db",
      { readOnly: true },
    );
    const link = db
      .prepare(
        "SELECT issuer,subject,account_id FROM fpl_identity_links WHERE account_id=?",
      )
      .get(user.id);
    assert.equal(link.account_id, user.id);
    subjects.add(link.issuer + "#" + link.subject);
    db.close();
    console.log(name, "online OK");
  }
  assert.equal(subjects.size, 1);
  assert.equal(new Set(users.values()).size, 6);
  await stop();
  return users;
}

async function newDevice(browser, users) {
  const location = fs.mkdtempSync(path.join(out, "device-"));
  const page = await browser.newPage();
  page.setDefaultTimeout(12000);
  const base = await start("presentation", 19364, true, location);
  await page.goto(base + "/__desktop/entry");
  await page.getByText("使用 FPL 账号登录").click();
  await page.locator("#username").fill(username);
  await page.locator("#password").fill(pw);
  await page.getByRole("button", { name: /登.*录/ }).click();
  await page.waitForURL(base + "/apps/**");
  const user = (await (await page.request.get(base + "/v1/auth/me")).json())
    .user;
  assert.notEqual(user.id, users.get("presentation"));
  await page.close();
  await stop();
  const db = new DatabaseSync(
    location + "/presentation/presentation/service.db",
    { readOnly: true },
  );
  assert.equal(
    db
      .prepare(
        "select count(*) n from presentation_projects where owner_user_id=?",
      )
      .get(user.id).n,
    0,
  );
  db.close();
  console.log("second device simulation OK");
}

(async () => {
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  let stopped = false;
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(12000);
    const users = await enroll(page, true);
    if (process.argv.includes("--merge")) {
      await merge(page, users);
      await stop();
      await newDevice(browser, users);
    }
    if (process.argv.includes("--offline")) {
      compose("stop");
      stopped = true;
      for (const [name, port] of workshops) {
        const base = await start(name, port, false);
        await page.goto(base + "/__desktop/entry");
        await page.getByText("离线使用上次登录的 FPL 账号").click();
        await page.waitForURL(base + "/apps/**");
        const res = await page.request.get(base + "/v1/auth/me");
        assert.equal((await res.json()).user.id, users.get(name));
        console.log(name, "offline restart OK");
      }
      compose("start");
      stopped = false;
      for (const [name, port] of workshops) {
        const base = "http://127.0.0.1:" + port;
        let status;
        for (let i = 0; i < 50; i++) {
          status = (await page.request.get(base + "/v1/auth/me")).status();
          if (status === 401) break;
          await new Promise((resolve) => setTimeout(resolve, 500));
        }
        assert.equal(status, 401);
        console.log(name, "reauthentication required OK");
      }
    }
    if (process.argv.includes("--rebind")) {
      const second = await browser.newPage();
      second.setDefaultTimeout(12000);
      account.name = "qa" + crypto.randomUUID().slice(0, 10);
      account.password = crypto.randomUUID() + "Ba7!";
      await stop();
      const targets = await enroll(second, false);
      for (const [name, id] of targets) assert.notEqual(id, users.get(name));
      await merge(second, targets, page);
      console.log("rebind OK");
    }
  } finally {
    try {
      await browser.close();
      await stop();
    } finally {
      if (stopped) compose("start");
    }
  }
})().catch((e) => {
  console.error(e.message.split("\n")[0].split("?")[0]);
  process.exitCode = 1;
});
