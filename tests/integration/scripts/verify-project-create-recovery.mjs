/** Chrome drops successful local Go responses. No synthetic HTTP success or external services. */
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { createHash } from "node:crypto";
import { audioEntry } from "./project-create-audio.mjs";
import { presentationEntry } from "./project-create-presentation.mjs";
import { browserTools } from "./browser-dependencies.mjs";

const [path, resultDir] = process.argv.slice(2);
process.umask(0o077);
const manifest = JSON.parse(await readFile(path, "utf8"));
const { chromium, expect } = browserTools();
const plans = {
  "audio-annotation": ["新建项目", "新建任务", ""],
  "visual-workshop": ["新建项目", "新建项目", "/canvas"],
  "video-editor": ["新建项目", "新建剪辑", "/editor"],
  "galgame-workshop": ["新建项目", "新建工程", "/editor"],
  "presentation-workshop": ["新建演示", "新建演示文稿", ""],
  "thought-workshop": ["新建知识库", "创建知识库", ""],
};

const report = {
  mode: "local Go, synthetic data, Chrome response fault injection",
  tests: [],
};
const sha = (bytes) => createHash("sha256").update(bytes).digest("hex");
const check = (value) => {
  if (!value) throw Error("check failed");
};
const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  for (const app of Object.keys(plans)) {
    const entries = ["home", "library"];
    if (app === "presentation-workshop")
      entries.push("copy", "template", "example", "conflict");
    if (app === "audio-annotation")
      entries.push("project-json", "recognition-json");
    for (const entry of entries) {
      const result = {
        app,
        entry,
        dropFirstDetail: app !== "audio-annotation" && entry !== "home",
        stage: "setup",
        passed: false,
      };
      report.tests.push(result);
      try {
        await exercise(manifest[app], result);
      } catch {
        result.passed = false;
        process.exitCode = 1;
      }
      if (!result.passed)
        console.error(app, result.entry, "failed at", result.stage);
      await save();
    }
  }
} finally {
  await browser.close();
}
function save() {
  return writeFile(
    join(resultDir, "summary.json"),
    JSON.stringify(report, null, 2) + "\n",
  );
}

async function exercise({ origin, cookies }, result) {
  check(/^http:\/\/127\.0\.0\.1:\d+$/.test(origin));
  const { app, entry, dropFirstDetail } = result;
  const [homeTitle, libraryTitle, suffix] = plans[app];
  const library = entry === "library";
  const audio = app === "audio-annotation";
  const isGalgame = app === "galgame-workshop";
  const collection =
    app === "thought-workshop" ? "knowledge-bases" : "projects";
  const api = "/v1/" + app + "/" + collection;
  const home = entry === "home";
  const narrow = library && app === "thought-workshop";
  const title = library ? libraryTitle : homeTitle;
  const context = await browser.newContext({
    serviceWorkers: "block",
    viewport: narrow
      ? { width: 390, height: 844 }
      : { width: 1440, height: 950 },
    reducedMotion: "reduce",
  });
  try {
    await context.addCookies(
      Object.entries(cookies)
        .filter(([, value]) => value)
        .map(([name, value]) => ({ name, value, url: origin })),
    );
    const page = await context.newPage();
    page.setDefaultTimeout(16000);
    const button = (name) => page.getByRole("button", { name, exact: true });
    const shot = (name) =>
      page.screenshot({
        path: join(resultDir, app + "-" + entry + "-" + name + ".png"),
      });
    const projectPath = (created) =>
      "/apps/" +
      app +
      "/" +
      collection +
      "/" +
      created +
      (isGalgame && library ? "/overview" : suffix);
    const fetchRows = async () => {
      const res = await context.request.get(origin + api, { maxRedirects: 0 });
      check(res.status() === 200);
      const body = await res.json();
      const rows = Array.isArray(body) ? body : body.items;
      check(Array.isArray(rows));
      return rows;
    };
    const ids = (rows) => rows.map((row) => row.id);
    const list = async () => ids(await fetchRows());
    const rows = await fetchRows();
    const before = ids(rows);
    result.initialCount = before.length;
    check(home ? before.length === 0 : before.length > 0);
    result.stage = "prepare entry";
    const settings = audio
      ? audioEntry({ page, entry, result, check, expect })
      : !home && !library
        ? await presentationEntry({
            page,
            origin,
            cookies,
            entry,
            rows,
            expect,
          })
        : {
            start: home ? "/core/home" : "/apps/" + app,
            action: button(title).first(),
            dialogTitle: ["presentation-workshop", "thought-workshop"].includes(
              app,
            )
              ? title
              : null,
            name: home ? "重试验收 " + app : "列表重试验收",
          };
    const { start, action, dialogTitle, name, endpoint = api } = settings;
    let postedTitle;
    let operation,
      body,
      created,
      invalid = false,
      manual = false,
      reread = false,
      gotLatest = false;
    const post = [],
      details = [];
    result.posts = post;
    result.detailReads = details;
    let errors = 0;
    page.on("pageerror", () => errors++);
    await context.route("**/*", async (route) => {
      const request = route.request(),
        url = new URL(request.url()),
        method = request.method();
      try {
        if (url.origin !== origin) return await route.abort("blockedbyclient");
        if (audio && method === "POST" && url.pathname === "/v1/files")
          return await settings.upload(route);
        if (method === "POST" && url.pathname === endpoint) {
          post.push(null);
          check(post.length === (manual ? 2 : 1));
          const id = request.headers()["x-fpl-operation-id"],
            data = request.postDataBuffer();
          check(id?.trim() && data?.length);
          const payload = JSON.parse(data.toString());
          check(payload.title?.trim());
          settings.validateRequest?.(payload);
          if (post.length === 1) {
            operation = id;
            postedTitle = payload.title;
            body = data;
          } else check(operation === id && body.equals(data));
          const res = await route.fetch({ maxRedirects: 0, maxRetries: 0 });
          post[post.length - 1] = res.status();
          check(res.ok());
          check(result.segmentFieldsOnly !== false);
          const receipt = await res.json();
          settings.validateProject?.(receipt);
          check(
            typeof receipt.id === "string" &&
              /^[a-zA-Z0-9_-]+$/.test(receipt.id),
          );
          if (app === "presentation-workshop") {
            check(postedTitle === name && receipt.title === name);
          }
          if (post.length === 1) {
            created = receipt.id;
            return await route.abort("failed");
          }
          check(receipt.id === created);
          result.sameOperationAndBody = true;
          result.bodySha256 = sha(body);
          result.operationSha256 = sha(operation);
          return await route.fulfill({ response: res });
        }
        if (
          method === "GET" &&
          manual &&
          created &&
          url.pathname === api + "/" + created &&
          !gotLatest
        ) {
          details.push(null);
          check(
            post.length === 2 &&
              details.length === (reread ? 2 : 1) &&
              new URL(page.url()).pathname ===
                (audio ? projectPath(created) : start),
          );
          const res = await route.fetch({ maxRedirects: 0, maxRetries: 0 });
          details[details.length - 1] = res.status();
          check(res.ok());
          const project = await res.json();
          check(project.id === created);
          settings.validateProject?.(project);
          if (dropFirstDetail && !reread) return await route.abort("failed");
          gotLatest = true;
          return await route.fulfill({ response: res });
        }
        // The editor derives and stores waveform peaks for the selected recording.
        if (
          audio &&
          gotLatest &&
          method === "PUT" &&
          url.pathname === api + "/" + created + "/waveform"
        )
          return await route.continue();
        if (
          !["GET", "HEAD", "OPTIONS"].includes(method) &&
          ((audio && url.pathname.startsWith("/v1/audio-annotation/")) ||
            /generate|generation|inference|completions|transcri|\/jobs|\/models|\/render/.test(
              url.pathname,
            ))
        ) {
          invalid = true;
          return await route.abort("blockedbyclient");
        }
        return await route.continue();
      } catch {
        invalid = true;
        await route.abort("failed").catch(() => {});
      }
    });
    result.stage = "launch";
    await page.goto(origin + start, { waitUntil: "domcontentloaded" });
    result.stage = "submit";
    if (settings.submit) await settings.submit();
    else await action.click();
    if (dialogTitle) {
      const dialog = page.getByRole("dialog", {
        name: dialogTitle,
        exact: true,
      });
      await dialog.getByRole("textbox").fill(name);
      await dialog
        .getByRole("button", {
          name: home ? "创建并打开" : "确认",
          exact: true,
        })
        .click();
    }
    result.stage = "unknown POST";
    const retry = audio
      ? await settings.waitForRetry()
      : button("重试上次创建");
    if (!audio) {
      await retry.waitFor();
      await expect(button("放弃重试")).toBeEnabled();
      await expect(action).toBeDisabled();
    }
    if (narrow) {
      for (const buttonToCheck of [retry, button("放弃重试")]) {
        await expect(buttonToCheck).toBeInViewport();
        const rect = await buttonToCheck.boundingBox();
        check(rect && rect.x >= 0 && rect.x + rect.width <= 390);
      }
    }
    // Observe the actual uncertain interval before allowing a manual replay.
    await page.waitForTimeout(1300);
    const once = [...before, created].sort();
    check(
      created && !before.includes(created) && post.length === 1 && !invalid,
    );
    expect((await list()).sort()).toEqual(once);
    await shot("uncertain");
    check(post.length === 1 && !invalid);
    if (settings.afterLoss) {
      result.stage = "delete source";
      await settings.afterLoss();
      result.sourceRemoved = true;
    }
    result.stage = "replay";
    manual = true;
    await retry.click();
    if (dropFirstDetail) {
      result.stage = "unknown GET";
      const reload = button("重新读取项目");
      await reload.waitFor();
      await page.waitForTimeout(1300);
      check(details.length === 1 && post.length === 2 && !invalid);
      await shot("reread");
      check(details.length === 1 && post.length === 2 && !invalid);
      reread = true;
      await reload.click();
    }
    result.stage = "open";
    const destination = projectPath(created);
    await page.waitForURL((url) => url.pathname === destination, {
      waitUntil: "domcontentloaded",
    });
    const ready = {
      "audio-annotation": page.locator("textarea[aria-label$='说话内容']"),
      "visual-workshop": page.locator(".project-header-title"),
      "video-editor": page.getByRole("textbox", {
        name: "项目名称",
        exact: true,
      }),
      "galgame-workshop": button(library ? "进入编辑器" : "资产"),
      "presentation-workshop": page.getByRole("textbox", {
        name: "文稿名称",
        exact: true,
      }),
      "thought-workshop": button("新建文档"),
    };
    result.stage = "destination ready";
    await ready[app].first().waitFor();
    if (audio) await settings.verifyEditor(ready[app].first());
    if (app === "presentation-workshop") {
      await expect(ready[app].first()).toHaveValue(name);
      if (settings.checkSource) {
        await settings.checkSource();
        result.sourcePreserved = true;
      }
    }
    await shot("opened");
    result.stage = "final state";
    expect((await list()).sort()).toEqual(once);
    check(
      !invalid &&
        !errors &&
        gotLatest &&
        details.length === (dropFirstDetail ? 2 : 1) &&
        post.length === 2 &&
        result.sameOperationAndBody,
    );
    check(
      new URL(page.url()).origin === origin &&
        new URL(page.url()).pathname === destination,
    );
    result.destination = destination.replace(
      "/" + collection + "/" + created,
      "/" + collection + "/{id}",
    );
    result.createdCount = once.length - before.length;
    result.passed = true;
    result.stage = "complete";
  } finally {
    await context.close();
  }
}
